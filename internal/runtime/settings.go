package runtime

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/cheetahbyte/project-callosum/internal/config"
	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// EffortDefault is the reasoning effort that sends none and leaves the
// upstream's own default. A request or a file names it to hide an effort
// set by a lower layer.
const EffortDefault = config.EffortDefault

// Efforts lists the reasoning efforts a request can name besides
// EffortDefault, lowest first.
func Efforts() []string { return append([]string(nil), config.Efforts...) }

// Setting is a resolved value and the layer that set it: "request",
// "connection" (the runtime's Soma sign-in), "env", "project", "user",
// "account" (the preferences of that sign-in's account), "default" or
// "conversation".
type Setting = config.Setting

// SettingsFile is a settings file the runtime looked for, with status
// "loaded", "absent" or "unavailable".
type SettingsFile = config.File

// Settings is the model configuration in effect, safe to show. Precedence,
// highest first: the request, the runtime's Soma connection, the environment defaults, the project file
// (Workspace/.callosum/config.toml, which may set only model and effort),
// the user file (DataDir/config.toml), the last known preferences of the
// connection's Soma account, the built-in default.
type Settings struct {
	Workspace   string
	UserFile    SettingsFile
	ProjectFile SettingsFile
	// Endpoint has no value when EndpointRedacted: the endpoint does not
	// parse or may embed a credential.
	Endpoint         Setting
	EndpointRedacted bool
	Upstream         Setting
	Model            Setting
	// Effort is one of Efforts or EffortDefault.
	Effort Setting
	// TokenSet says whether a token is known. Its value is never shown; it
	// comes from the request, the Soma connection or the environment default,
	// never a settings file.
	TokenSet bool
}

// Settings resolves the model configuration a new run with choice as its
// Request.Model would use, with the source of each setting. It reads at
// most the two settings files, contacts nothing and opens no history. A
// missing setting is not an error; a refused file or value is an
// *inference.InputError ("settings") that names no value.
func (rt *Runtime) Settings(choice inference.Config) (Settings, error) {
	eff, err := rt.loadSettings(choice)
	if err != nil {
		return Settings{}, err
	}
	return shownSettings(eff), nil
}

// loadSettings resolves the layers for a request that chooses choice.
// Without a usable workspace or data directory their file is not read; the
// operation that needs the path reports it.
func (rt *Runtime) loadSettings(choice inference.Config) (config.Effective, error) {
	return rt.resolveSettings(choice, nil)
}

// resolveSettings is loadSettings with the account preferences just read, or
// with the last known ones when account is nil.
func (rt *Runtime) resolveSettings(choice inference.Config, account *config.Account) (config.Effective, error) {
	workspace, _ := rt.canonicalWorkspace()
	home := rt.opt.DataDir
	if !filepath.IsAbs(home) {
		home = ""
	}
	conn, err := readSomaConnection(home)
	if err != nil {
		return config.Effective{}, &inference.InputError{Field: "settings", Message: err.Error()}
	}
	var connection *config.Connection
	if conn != nil {
		if account == nil {
			account = readSomaAccount(home, *conn)
		}
		connection = &config.Connection{Endpoint: conn.Endpoint, Upstream: conn.Upstream, Model: conn.Model, Effort: conn.Effort, Account: *account}
	}
	eff, err := config.Load(config.Input{
		Connection: connection,
		Workspace:  workspace, Home: home, Getenv: rt.opt.Environment,
		Endpoint: choice.Endpoint, Upstream: choice.Upstream, Model: choice.Model, Effort: choice.Effort,
		TokenSet: choice.Token != "",
	})
	if err != nil {
		return eff, &inference.InputError{Field: "settings", Message: err.Error()}
	}
	return eff, nil
}

// somaConfig returns the Soma target of eff with the credential that belongs
// to its endpoint. Only the endpoint a connection was made with gets its
// token or registered key, even when it is replaced after eff was resolved,
// and no other credential ever stands in for it: a manual token is never
// combined with a stored key.
func (rt *Runtime) somaConfig(eff config.Effective) (inference.Config, error) {
	if eff.Endpoint.Source != config.SourceConnection {
		token := ""
		if rt.opt.Environment != nil {
			token = rt.opt.Environment(config.EnvToken)
		}
		return eff.Inference(token), nil
	}
	conn, err := readSomaConnection(rt.opt.DataDir)
	if err != nil || conn == nil || conn.Endpoint != eff.Endpoint.Value {
		return inference.Config{}, &inference.InputError{Field: "token", Message: "the Soma connection changed; try again"}
	}
	cred, err := rt.connectionConfig(*conn)
	if err != nil {
		return inference.Config{}, err
	}
	cfg := eff.Inference(cred.Token)
	cfg.Identity = cred.Identity
	return cfg, nil
}

// emitSettings reports the settings of a run about to be accepted.
func emitSettings(eff config.Effective, emit func(Event)) {
	shown := shownSettings(eff)
	emit(Event{Kind: EventSettings, Settings: &shown})
}

func shownSettings(eff config.Effective) Settings {
	s := Settings{
		Workspace: eff.Workspace, UserFile: eff.User, ProjectFile: eff.Project,
		Endpoint: eff.Endpoint, Upstream: eff.Upstream, Model: eff.Model, Effort: eff.Effort, TokenSet: eff.TokenSet,
	}
	if _, ok := eff.ShownEndpoint(); !ok {
		s.Endpoint.Value, s.EndpointRedacted = "", true
	}
	return s
}

// target returns the model configuration of req's run from the resolved
// settings: it names a setting nothing supplied, validates the request and
// verifies a configured effort with the gateway's catalog, so that it is
// applied or refused, never replaced. Nothing was recorded and no
// inference request was sent when it fails.
func (rt *Runtime) target(ctx context.Context, eff config.Effective, req Request) (inference.Config, error) {
	if err := eff.Require(); err != nil {
		if missing, ok := errors.AsType[*config.MissingError](err); ok {
			return inference.Config{}, &inference.InputError{Field: missing.Setting, Message: missing.Error()}
		}
		return inference.Config{}, err
	}
	cfg := eff.Inference(req.Model.Token)
	if req.Model.Token == "" {
		var err error
		if cfg, err = rt.somaConfig(eff); err != nil {
			return inference.Config{}, err
		}
	}
	cfg.Budget, cfg.Activity = req.Model.Budget, req.Model.Activity
	if err := inference.Validate(ctx, cfg, req.Prompt); err != nil {
		return inference.Config{}, err
	}
	if err := inference.CheckEffort(ctx, cfg); err != nil {
		if ie, ok := errors.AsType[*inference.InputError](err); ok && ie.Field == "effort" {
			return inference.Config{}, &RefusalError{Reason: RefusedEffort, Detail: ie.Message, Err: errors.New(ie.Message)}
		}
		return inference.Config{}, err
	}
	return cfg, nil
}

// savedTarget resolves a run on saved work without contacting the gateway.
// An endpoint mismatch is refused before a catalog lookup can send a token.
func savedTarget(ctx context.Context, store *history.Store, workspace string, eff config.Effective, d admission) (config.Kept, bool, error) {
	var saved history.Binding
	var effort string
	var err error
	switch {
	case d.AskDuring != "":
		d.sideOf = d.AskDuring
		var rec history.RunRecord
		if rec, err = store.Inspect(ctx, d.AskDuring); err == nil && rec.Workspace != workspace {
			err = history.ErrRunWorkspace
		}
		saved = history.Binding{Endpoint: rec.Endpoint, Upstream: rec.Upstream, Model: rec.Model}
	case d.Conversation != "" || d.HandoffOf != "":
		_, saved, effort, err = store.BoundTarget(ctx, workspace, d.Conversation+d.HandoffOf)
	default:
		return config.Kept{Effective: eff}, false, nil
	}
	if err != nil {
		if d.FollowUpDuring != "" {
			return config.Kept{}, false, &RefusalError{Reason: RefusedFollowUp, RunID: d.FollowUpDuring, Err: err}
		}
		return config.Kept{}, false, beginError(err, d)
	}
	if eff.Endpoint.Value != "" && eff.Endpoint.Value != saved.Endpoint {
		return config.Kept{}, false, beginError(history.ErrMismatch, d)
	}
	if d.Conversation != "" {
		eff = eff.ResumeTarget(saved.Upstream, saved.Model, effort)
		changed := eff.Upstream.Value != saved.Upstream || eff.Model.Value != saved.Model || eff.Inference("").Effort != effort
		return config.Kept{Effective: eff}, changed, nil
	}
	// Side questions and handoffs retain their existing upstream checks.
	eff = eff.KeepUpstream(saved.Upstream, saved.Model)
	if eff.Upstream.Value != "" && eff.Upstream.Value != saved.Upstream {
		return config.Kept{}, false, beginError(history.ErrMismatch, d)
	}
	kept, err := eff.KeepModel(saved.Model, d.HandoffOf != "")
	if mismatch, ok := errors.AsType[*config.ModelMismatchError](err); ok {
		return kept, false, &RefusalError{
			Reason: RefusedModel, RunID: d.AskDuring, Detail: mismatch.Error(),
			Err: fmt.Errorf("%w: %w", history.ErrMismatch, mismatch),
		}
	}
	return kept, false, err
}
