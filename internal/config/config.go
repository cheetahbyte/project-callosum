// Package config resolves the settings of an invocation: the Soma endpoint,
// upstream, model and reasoning effort, each with the layer that set it.
//
// Precedence, highest first: the request (a flag, a session command or an
// embedding caller's choice), the runtime's own Soma connection, environment,
// project file, user file, the preferences of the connection's Soma account,
// built-in default. For continuations, the last saved target takes
// precedence over the environment and files, below explicit choices.
//
//	eff, err := config.Load(config.Input{
//		Workspace: cwd, Home: home, Getenv: os.Getenv, Model: flagModel, Effort: flagEffort,
//	})
//
// A continuation applies ResumeTarget to the resolved settings, then checks
// Require and takes its Soma target from Inference. A side question or
// handoff applies KeepModel instead.
//
// The user file is Home/config.toml and may set endpoint, upstream, model
// and effort. The project file is Workspace/.callosum/config.toml (parent
// directories are never searched) and may set only model and effort: a
// project cannot choose where data is sent, supply a credential or grant
// access. The token is read from the environment only, and only as present
// or absent. Errors are safe to show: they name files, lines and setting
// names, never values or file content.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode"

	"github.com/BurntSushi/toml"

	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// Source names the layer a setting came from.
type Source string

// Sources, highest precedence first. SourceConversation is never returned by
// Load: it marks a setting taken from a saved conversation.
const (
	SourceRequest      Source = "request"
	SourceConnection   Source = "connection"
	SourceEnv          Source = "env"
	SourceProject      Source = "project"
	SourceUser         Source = "user"
	SourceAccount      Source = "account"
	SourceDefault      Source = "default"
	SourceConversation Source = "conversation"
)

// EffortDefault is the effort that sends no reasoning effort, leaving the
// upstream's own default. It is the built-in default, and a layer can name
// it to hide an effort set by a lower layer.
const EffortDefault = "default"

// Efforts lists the reasoning efforts Soma accepts, lowest first.
var Efforts = inference.Efforts

// MaxFileBytes is the largest configuration file read.
const MaxFileBytes = 65536

// Environment variables read by Load.
const (
	EnvEndpoint = "SOMA_URL"
	EnvToken    = "SOMA_TOKEN"
	EnvUpstream = "SOMA_UPSTREAM"
	EnvModel    = "SOMA_MODEL"
	EnvEffort   = "CALLOSUM_EFFORT"
)

// Setting is a resolved value and the layer that set it. A blank Value with
// SourceDefault means nothing set it.
type Setting struct {
	Value  string
	Source Source
}

// File statuses.
const (
	StatusLoaded      = "loaded"
	StatusAbsent      = "absent"
	StatusUnavailable = "unavailable" // no home directory or workspace is known
)

// File is a configuration file Load looked for.
type File struct {
	Path   string
	Status string
}

// Effective is the resolved configuration.
type Effective struct {
	Workspace     string
	User, Project File
	Endpoint      Setting
	Upstream      Setting
	Model         Setting
	// Effort is one of Efforts or EffortDefault.
	Effort Setting
	// TokenSet says whether a token is known: from the request, the Soma
	// connection when Endpoint has SourceConnection, or the environment. Its
	// value is never part of the configuration.
	TokenSet bool
}

// Input is what Load resolves from.
type Input struct {
	// Workspace is the absolute workspace directory.
	Workspace string
	// Home is the absolute Callosum home directory, or "" when unknown.
	Home string
	// Getenv reads the environment; a blank value is unset.
	Getenv func(string) string
	// Endpoint, Upstream, Model and Effort are the request's own choices,
	// or "". TokenSet says the request brought a token.
	Endpoint, Upstream, Model, Effort string
	TokenSet                          bool
	// Connection is the Soma sign-in the runtime keeps, or nil. A request
	// with an endpoint or token of its own does not use it.
	Connection *Connection
}

// Connection is a Soma sign-in without its token. Its endpoint and token
// belong together: neither combines with one from another layer.
type Connection struct {
	Endpoint string
	// Upstream, Model and Effort were chosen for this runtime, or are "".
	Upstream, Model, Effort string
	// Account holds what its Soma account prefers.
	Account Account
}

// Account is a Soma account's preferences, each "" without one. They are the
// lowest layer. Model applies only with the account's Upstream, and Effort
// only with the account's target, unless the account names none: neither was
// meant for a target chosen elsewhere.
type Account struct{ Upstream, Model, Effort string }

// FileError reports a configuration file that was refused.
type FileError struct {
	Path   string
	Reason string
}

func (e *FileError) Error() string { return fmt.Sprintf("configuration file %s: %s", e.Path, e.Reason) }

// Load resolves the effective configuration. It reads at most the two
// configuration files and contacts nothing.
func Load(in Input) (Effective, error) {
	eff := Effective{Workspace: in.Workspace, User: File{Status: StatusUnavailable}}
	var user, project map[string]string
	var err error
	if in.Home != "" {
		eff.User.Path = filepath.Join(in.Home, "config.toml")
		if user, eff.User.Status, err = readFile(eff.User.Path, userKeys, "a user file can set endpoint, upstream, model and effort"); err != nil {
			return eff, err
		}
	}
	eff.Project.Status = StatusUnavailable
	if in.Workspace != "" {
		eff.Project.Path = filepath.Join(in.Workspace, ".callosum", "config.toml")
		if project, eff.Project.Status, err = readFile(eff.Project.Path, projectKeys, "a project file can set only model and effort"); err != nil {
			return eff, err
		}
	}
	env := func(key string) string {
		if in.Getenv == nil {
			return ""
		}
		return strings.TrimSpace(in.Getenv(key))
	}
	if v := env(EnvEffort); v != "" && !validEffort(v) {
		return eff, fmt.Errorf("%s must be one of %s", EnvEffort, effortNames())
	}
	if in.Effort != "" && !validEffort(in.Effort) {
		return eff, fmt.Errorf("--effort must be one of %s", effortNames())
	}
	for _, name := range []struct{ value, what string }{
		{in.Model, "--model"}, {in.Upstream, "the requested upstream"}, {env(EnvModel), EnvModel}, {env(EnvUpstream), EnvUpstream},
	} {
		if strings.IndexFunc(name.value, unicode.IsControl) >= 0 {
			return eff, fmt.Errorf("%s must not contain control characters", name.what)
		}
	}
	var conn Connection
	if in.Connection != nil && in.Endpoint == "" && !in.TokenSet {
		conn = *in.Connection
	}
	eff.Endpoint = first(Setting{}, Setting{in.Endpoint, SourceRequest}, Setting{conn.Endpoint, SourceConnection}, Setting{env(EnvEndpoint), SourceEnv}, Setting{user["endpoint"], SourceUser})
	eff.Upstream = first(Setting{}, Setting{in.Upstream, SourceRequest}, Setting{conn.Upstream, SourceConnection}, Setting{env(EnvUpstream), SourceEnv}, Setting{user["upstream"], SourceUser},
		Setting{conn.Account.Upstream, SourceAccount})
	account := conn.Account
	if eff.Upstream.Value != account.Upstream {
		account.Model = ""
	}
	eff.Model = first(Setting{}, Setting{in.Model, SourceRequest}, Setting{conn.Model, SourceConnection}, Setting{env(EnvModel), SourceEnv},
		Setting{project["model"], SourceProject}, Setting{user["model"], SourceUser}, Setting{account.Model, SourceAccount})
	if conn.Account.Upstream != "" && (eff.Upstream.Value != conn.Account.Upstream || eff.Model.Value != conn.Account.Model) {
		account.Effort = ""
	}
	eff.Effort = first(Setting{Value: EffortDefault}, Setting{in.Effort, SourceRequest}, Setting{conn.Effort, SourceConnection}, Setting{env(EnvEffort), SourceEnv},
		Setting{project["effort"], SourceProject}, Setting{user["effort"], SourceUser}, Setting{account.Effort, SourceAccount})
	eff.TokenSet = in.TokenSet || conn.Endpoint != "" || env(EnvToken) != ""
	return eff, nil
}

// first returns the first layer with a value, or fallback as the built-in
// default.
func first(fallback Setting, layers ...Setting) Setting {
	for _, l := range layers {
		if l.Value != "" {
			return l
		}
	}
	fallback.Source = SourceDefault
	return fallback
}

var (
	userKeys    = []string{"endpoint", "upstream", "model", "effort"}
	projectKeys = []string{"model", "effort"}
)

func validEffort(v string) bool { return v == EffortDefault || slices.Contains(Efforts, v) }

func effortNames() string { return EffortDefault + ", " + strings.Join(Efforts, ", ") }

// readFile reads the settings of the file at path, which may set only
// allowed keys. A missing file is not an error.
func readFile(path string, allowed []string, rule string) (map[string]string, string, error) {
	refuse := func(reason string) (map[string]string, string, error) {
		return nil, "", &FileError{Path: path, Reason: reason}
	}
	// A symlink could point the parser, and its error text, at any file.
	info, err := os.Lstat(path)
	// Below something that is not a directory there is no file either.
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return nil, StatusAbsent, nil
	}
	if err != nil {
		return refuse("cannot be read")
	}
	if !info.Mode().IsRegular() || info.Size() > MaxFileBytes {
		return refuse(fmt.Sprintf("must be a regular file of at most %d bytes, not a link or directory", MaxFileBytes))
	}
	data, err := os.ReadFile(path) //nolint:gosec // The path is the fixed configuration file of the home or workspace.
	if err != nil || len(data) > MaxFileBytes {
		return refuse("cannot be read")
	}
	var raw map[string]any
	if err := toml.Unmarshal(data, &raw); err != nil {
		if pe, ok := errors.AsType[toml.ParseError](err); ok {
			return refuse(fmt.Sprintf("not valid TOML at line %d", pe.Position.Line))
		}
		return refuse("not valid TOML")
	}
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := map[string]string{}
	for _, k := range keys {
		if !slices.Contains(allowed, k) {
			if k == "token" {
				return refuse("credentials are never read from a file (setting \"token\"): set " + EnvToken + " in the environment; " + rule)
			}
			return refuse(fmt.Sprintf("unknown setting %q: %s", printable(k), rule))
		}
		v, ok := raw[k].(string)
		switch {
		case !ok:
			return refuse(fmt.Sprintf("setting %s must be a string", k))
		case k == "effort" && !validEffort(v):
			return refuse("effort must be one of " + effortNames())
		case strings.TrimSpace(v) == "" || strings.IndexFunc(v, unicode.IsControl) >= 0:
			return refuse(fmt.Sprintf("setting %s must not be blank or contain control characters", k))
		}
		out[k] = v
	}
	return out, StatusLoaded, nil
}

// printable bounds a setting name from a file for display.
func printable(key string) string {
	const limit = 64
	if len(key) > limit {
		key = key[:limit]
	}
	return strings.ToValidUTF8(key, "?")
}

// ResumeTarget overlays the last saved target beneath the request's own
// choices. It never changes the endpoint or token.
func (e Effective) ResumeTarget(upstream, model, effort string) Effective {
	if e.Upstream.Source != SourceRequest {
		e.Upstream = Setting{Value: upstream, Source: SourceConversation}
	}
	if e.Model.Source != SourceRequest {
		e.Model = Setting{Value: model, Source: SourceConversation}
	}
	if e.Effort.Source != SourceRequest {
		if effort == "" {
			effort = EffortDefault
		}
		e.Effort = Setting{Value: effort, Source: SourceConversation}
	}
	return e
}

// KeepUpstream replaces account preferences for a side question or handoff on
// work saved with upstream and model: a preference picks targets for new
// conversations and must not get in the way of saved ones.
func (e Effective) KeepUpstream(upstream, model string) Effective {
	if e.Effort.Source == SourceAccount && (e.Upstream.Value != upstream || e.Model.Value != model) {
		e.Effort = Setting{Value: EffortDefault, Source: SourceDefault}
	}
	if e.Upstream.Source == SourceAccount {
		e.Upstream = Setting{Value: upstream, Source: SourceConversation}
	}
	return e
}

// Kept is the configuration of a run on saved work.
type Kept struct {
	Effective
	// SwitchModel says that a handoff may start its new conversation on
	// the configured model: the request named it.
	SwitchModel bool
	// SwitchedFrom is the saved model a handoff leaves, or "".
	SwitchedFrom string
}

// ModelMismatchError refuses a run on a saved conversation whose requested
// model differs from the conversation's.
type ModelMismatchError struct {
	Saved, Chosen string
}

func (e *ModelMismatchError) Error() string {
	return fmt.Sprintf("this interaction is bound to model %q and the requested model is %q", e.Saved, e.Chosen)
}

// KeepModel applies the rule that a saved conversation keeps its model, so
// that its saved text is never sent to another model implicitly. saved is
// the model of the run a side question asks during or the conversation a
// handoff starts from. Ordinary continuations use ResumeTarget instead.
//
// A model that the environment, a configuration file or nothing chose
// yields to saved (SourceConversation): those are defaults, which pick
// models for new conversations. A model the request names must equal
// saved, or the run is refused with a *ModelMismatchError. The one
// exception is a handoff: its new conversation starts on the requested
// model, reported in SwitchedFrom.
func (e Effective) KeepModel(saved string, handoff bool) (Kept, error) {
	k := Kept{Effective: e}
	if e.Model.Source != SourceRequest {
		k.Model = Setting{Value: saved, Source: SourceConversation}
		return k, nil
	}
	k.SwitchModel = handoff
	switch {
	case e.Model.Value == saved:
	case handoff:
		k.SwitchedFrom = saved
	default:
		return k, &ModelMismatchError{Saved: saved, Chosen: e.Model.Value}
	}
	return k, nil
}

// MissingError reports a setting a model request needs that nothing set.
type MissingError struct {
	Setting string // "endpoint", "token", "upstream" or "model"
}

func (e *MissingError) Error() string {
	switch e.Setting {
	case "endpoint":
		return "set " + EnvEndpoint + " before running inference, or endpoint in the user configuration file, or run: callosum soma connect; on a personal host, connect Soma from the paired Mac"
	case "token":
		return "set " + EnvToken + " before running inference; the token is read from the environment only; or run: callosum soma connect; on a personal host, connect Soma from the paired Mac"
	case "upstream":
		return "set " + EnvUpstream + " before running inference, or upstream in the user configuration file, or choose a default model in your Soma account or with: callosum soma use; on a personal host, choose a model on the paired Mac"
	}
	return "set " + EnvModel + " before running inference, pass --model, set model in a configuration file, or choose a default model in your Soma account or with: callosum soma use; see: callosum config"
}

// Require returns a *MissingError for the first of endpoint, token,
// upstream and model that nothing set, or nil.
func (e Effective) Require() error {
	switch {
	case e.Endpoint.Value == "":
		return &MissingError{Setting: "endpoint"}
	case !e.TokenSet:
		return &MissingError{Setting: "token"}
	case e.Upstream.Value == "":
		return &MissingError{Setting: "upstream"}
	case e.Model.Value == "":
		return &MissingError{Setting: "model"}
	}
	return nil
}

// Inference returns the Soma target of a run with this configuration and
// token. EffortDefault sends no effort. Verify a configured effort with
// inference.CheckEffort before the run.
func (e Effective) Inference(token string) inference.Config {
	effort := e.Effort.Value
	if effort == EffortDefault {
		effort = ""
	}
	return inference.Config{Endpoint: e.Endpoint.Value, Token: token, Upstream: e.Upstream.Value, Model: e.Model.Value, Effort: effort}
}

// ShownEndpoint returns the endpoint for display. ok is false, with no
// value, for a URL that does not parse or carries user information, a
// query or a fragment, where a credential may be embedded.
func (e Effective) ShownEndpoint() (endpoint string, ok bool) {
	u, err := url.Parse(e.Endpoint.Value)
	if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", false
	}
	return e.Endpoint.Value, true
}
