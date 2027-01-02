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
	"github.com/cheetahbyte/project-callosum/internal/loginshell"
)

type Source string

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

const EffortDefault = "default"

var Efforts = inference.Efforts

const MaxFileBytes = 65536

const (
	EnvEndpoint = "SOMA_URL"
	EnvToken    = "SOMA_TOKEN"
	EnvUpstream = "SOMA_UPSTREAM"
	EnvModel    = "SOMA_MODEL"
	EnvEffort   = "CALLOSUM_EFFORT"
)

type Setting struct {
	Value  string
	Source Source
}

const (
	StatusLoaded      = "loaded"
	StatusAbsent      = "absent"
	StatusUnavailable = "unavailable"
)

type File struct {
	Path   string
	Status string
}

type Effective struct {
	Workspace     string
	User, Project File
	Endpoint      Setting
	Upstream      Setting
	Model         Setting
	Effort        Setting
	TokenSet      bool
	ShellPassEnv  []string
}

type Input struct {
	// Workspace is the absolute workspace directory.
	Workspace string
	// Home is the absolute Callosum home directory, or "" when unknown.
	Home                              string
	Getenv                            func(string) string
	Endpoint, Upstream, Model, Effort string
	TokenSet                          bool
	Connection                        *Connection
}

type Connection struct {
	Endpoint                string
	Upstream, Model, Effort string
	Account                 Account
}

type Account struct{ Upstream, Model, Effort string }

type FileError struct {
	Path   string
	Reason string
}

func (e *FileError) Error() string { return fmt.Sprintf("configuration file %s: %s", e.Path, e.Reason) }

func Load(in Input) (Effective, error) {
	eff := Effective{Workspace: in.Workspace, User: File{Status: StatusUnavailable}}
	var user, project fileValues
	var err error
	if in.Home != "" {
		eff.User.Path = filepath.Join(in.Home, "config.toml")
		if user, eff.User.Status, err = readFile(eff.User.Path, userKeys, "a user file can set endpoint, upstream, model, effort and shell_pass_env"); err != nil {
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
	eff.Endpoint = first(Setting{}, Setting{in.Endpoint, SourceRequest}, Setting{conn.Endpoint, SourceConnection}, Setting{env(EnvEndpoint), SourceEnv}, Setting{user.strings["endpoint"], SourceUser})
	eff.Upstream = first(Setting{}, Setting{in.Upstream, SourceRequest}, Setting{conn.Upstream, SourceConnection}, Setting{env(EnvUpstream), SourceEnv}, Setting{user.strings["upstream"], SourceUser},
		Setting{conn.Account.Upstream, SourceAccount})
	account := conn.Account
	if eff.Upstream.Value != account.Upstream {
		account.Model = ""
	}
	eff.Model = first(Setting{}, Setting{in.Model, SourceRequest}, Setting{conn.Model, SourceConnection}, Setting{env(EnvModel), SourceEnv},
		Setting{project.strings["model"], SourceProject}, Setting{user.strings["model"], SourceUser}, Setting{account.Model, SourceAccount})
	if conn.Account.Upstream != "" && (eff.Upstream.Value != conn.Account.Upstream || eff.Model.Value != conn.Account.Model) {
		account.Effort = ""
	}
	eff.Effort = first(Setting{Value: EffortDefault}, Setting{in.Effort, SourceRequest}, Setting{conn.Effort, SourceConnection}, Setting{env(EnvEffort), SourceEnv},
		Setting{project.strings["effort"], SourceProject}, Setting{user.strings["effort"], SourceUser}, Setting{account.Effort, SourceAccount})
	eff.TokenSet = in.TokenSet || conn.Endpoint != "" || env(EnvToken) != ""
	eff.ShellPassEnv = user.shellPassEnv
	return eff, nil
}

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
	userKeys    = []string{"endpoint", "upstream", "model", "effort", "shell_pass_env"}
	projectKeys = []string{"model", "effort"}
)

type fileValues struct {
	strings      map[string]string
	shellPassEnv []string
}

func validEffort(v string) bool { return v == EffortDefault || slices.Contains(Efforts, v) }

func effortNames() string { return EffortDefault + ", " + strings.Join(Efforts, ", ") }

func readFile(path string, allowed []string, rule string) (fileValues, string, error) {
	refuse := func(reason string) (fileValues, string, error) {
		return fileValues{}, "", &FileError{Path: path, Reason: reason}
	}
	// A symlink could point the parser, and its error text, at any file.
	info, err := os.Lstat(path)
	// Below something that is not a directory there is no file either.
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return fileValues{}, StatusAbsent, nil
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
	out := fileValues{strings: map[string]string{}}
	for _, k := range keys {
		if !slices.Contains(allowed, k) {
			if k == "token" {
				return refuse("credentials are never read from a file (setting \"token\"): set " + EnvToken + " in the environment; " + rule)
			}
			return refuse(fmt.Sprintf("unknown setting %q: %s", printable(k), rule))
		}
		if reason := decodeSetting(&out, k, raw[k]); reason != "" {
			return refuse(reason)
		}
	}
	return out, StatusLoaded, nil
}

func decodeSetting(out *fileValues, k string, raw any) string {
	if k == "shell_pass_env" {
		names, reason := parseShellPassEnv(raw)
		if reason != "" {
			return reason
		}
		out.shellPassEnv = names
		return ""
	}
	v, ok := raw.(string)
	switch {
	case !ok:
		return fmt.Sprintf("setting %s must be a string", k)
	case k == "effort" && !validEffort(v):
		return "effort must be one of " + effortNames()
	case strings.TrimSpace(v) == "" || strings.IndexFunc(v, unicode.IsControl) >= 0:
		return fmt.Sprintf("setting %s must not be blank or contain control characters", k)
	}
	out.strings[k] = v
	return ""
}

func parseShellPassEnv(v any) ([]string, string) {
	items, ok := v.([]any)
	if !ok {
		return nil, "setting shell_pass_env must be a list of environment variable names"
	}
	var out []string
	for _, item := range items {
		name, ok := item.(string)
		if !ok || name == "" || strings.ContainsAny(name, "= \t\r\n") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return nil, "setting shell_pass_env must contain valid environment variable names"
		}
		if loginshell.AlwaysWithheld(name) {
			return nil, "setting shell_pass_env cannot pass protected runtime variables"
		}
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out, ""
}

func printable(key string) string {
	const limit = 64
	if len(key) > limit {
		key = key[:limit]
	}
	return strings.ToValidUTF8(key, "?")
}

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

func (e Effective) KeepUpstream(upstream, model string) Effective {
	if e.Effort.Source == SourceAccount && (e.Upstream.Value != upstream || e.Model.Value != model) {
		e.Effort = Setting{Value: EffortDefault, Source: SourceDefault}
	}
	if e.Upstream.Source == SourceAccount {
		e.Upstream = Setting{Value: upstream, Source: SourceConversation}
	}
	return e
}

type Kept struct {
	Effective
	SwitchModel  bool
	SwitchedFrom string
}

type ModelMismatchError struct {
	Saved, Chosen string
}

func (e *ModelMismatchError) Error() string {
	return fmt.Sprintf("this interaction is bound to model %q and the requested model is %q", e.Saved, e.Chosen)
}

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

type MissingError struct {
	Setting string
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
