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

const EffortDefault = config.EffortDefault

func Efforts() []string { return append([]string(nil), config.Efforts...) }

type Setting = config.Setting

type SettingsFile = config.File

type Settings struct {
	Workspace        string
	UserFile         SettingsFile
	ProjectFile      SettingsFile
	Endpoint         Setting
	EndpointRedacted bool
	Upstream         Setting
	Model            Setting
	Effort           Setting
	TokenSet         bool
}

func (rt *Runtime) Settings(choice inference.Config) (Settings, error) {
	eff, err := rt.loadSettings(choice)
	if err != nil {
		return Settings{}, err
	}
	return shownSettings(eff), nil
}

func (rt *Runtime) loadSettings(choice inference.Config) (config.Effective, error) {
	return rt.resolveSettings(choice, nil)
}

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
	cfg.Budget, cfg.Activity, cfg.Detail = req.Model.Budget, req.Model.Activity, req.Model.Detail
	if err := inference.Validate(ctx, cfg, req.Prompt); err != nil {
		return inference.Config{}, err
	}
	window, err := inference.CheckModel(ctx, cfg)
	if err != nil {
		if ie, ok := errors.AsType[*inference.InputError](err); ok && ie.Field == "effort" {
			return inference.Config{}, &RefusalError{Reason: RefusedEffort, Detail: ie.Message, Err: errors.New(ie.Message)}
		}
		return inference.Config{}, err
	}
	cfg.ContextWindow = window
	return cfg, nil
}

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
