// Package mcp is a small Model Context Protocol client for one stdio
// server that the user defines in a file of their own.
//
// LoadDefinition reads and validates that file; nothing is started. New
// returns a Client that launches the server only when a tool call first
// needs it, in its own process group, with only the environment the
// definition names, and never restarts it:
//
//	def, err := mcp.LoadDefinition(path, workspace)
//	client := mcp.New(def)
//	defer client.Close()
//	result, err := client.Handle(ctx, mcp.ToolCall, args)
//
// Handle answers the model-facing tools ToolList and ToolCall with a JSON
// Report. Callosum keeps no allowlist: the server lists its tools and
// decides which calls it allows, so a denial is the server's tool error.
// Server text is bounded before it is returned and is never logged.
package mcp

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Bounds of a definition.
const (
	MaxDefinitionBytes  = 64 << 10
	DefaultStartTimeout = 10 * time.Second
	MaxStartTimeout     = 60 * time.Second
	DefaultCallTimeout  = 30 * time.Second
	MaxCallTimeout      = 120 * time.Second

	maxCommandArgs = 64
	maxEnvEntries  = 64
	maxValueBytes  = 4 << 10
)

// serverPATH is the only variable a server gets that its definition does
// not name. It holds no secret.
const serverPATH = "/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin"

var (
	serverName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	envName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
)

// Definition is a validated server definition.
type Definition struct {
	Name    string
	Command []string // Command[0] is an absolute path
	// Cwd is the server's working directory; empty means a new, empty
	// temporary directory that Close removes.
	Cwd string
	// Env is the server's whole environment as KEY=VALUE.
	Env          []string
	StartTimeout time.Duration
	CallTimeout  time.Duration
	// SHA256 is the hex digest of the definition file.
	SHA256 string
}

// DefinitionError is a safe reason a definition was refused. It never
// holds file content.
type DefinitionError struct{ Reason string }

func (e *DefinitionError) Error() string { return "MCP server definition: " + e.Reason }

func refuse(format string, args ...any) error {
	return &DefinitionError{Reason: fmt.Sprintf(format, args...)}
}

// file is the JSON form of a definition.
type file struct {
	Name    *string           `json:"name"`
	Command []string          `json:"command"`
	Cwd     string            `json:"cwd"`
	Env     map[string]string `json:"env"`
	PassEnv []string          `json:"pass_env"`
	// Tools is the allowlist of an earlier format, refused when present.
	Tools               json.RawMessage `json:"tools"`
	StartTimeoutSeconds *int            `json:"start_timeout_seconds"`
	CallTimeoutSeconds  *int            `json:"call_timeout_seconds"`
}

// LoadDefinition reads the definition at path. The file must be a regular
// file of at most MaxDefinitionBytes that the invoking user owns, that
// nobody else can write, and that lies outside workspace (an absolute
// directory free of symlinks): a workspace cannot define what runs as the
// user. It is one JSON object
//
//	{"name": "notes", "command": ["/abs/server", "arg"],
//	 "cwd"?: "/abs/dir", "env"?: {"KEY": "value"}, "pass_env"?: ["NAME"],
//	 "start_timeout_seconds"?: 1..60, "call_timeout_seconds"?: 1..120}
//
// The server's environment is a fixed PATH, env, and the invoker's
// variables named by pass_env, each of which must be set. Nothing else is
// inherited. Errors are *DefinitionError and never quote the file.
func LoadDefinition(path, workspace string) (Definition, error) {
	// Absolute first: the current directory may itself be a symlink.
	resolved, err := filepath.Abs(path)
	if err == nil {
		resolved, err = filepath.EvalSymlinks(resolved)
	}
	if err != nil {
		return Definition{}, refuse("the file cannot be found")
	}
	if err = checkOutsideWorkspace(workspace, resolved); err != nil {
		return Definition{}, err
	}
	raw, err := readOwned(resolved)
	if err != nil {
		return Definition{}, err
	}
	f, err := decodeDefinition(raw)
	if err != nil {
		return Definition{}, err
	}
	def, err := f.validate()
	if err != nil {
		return Definition{}, err
	}
	sum := sha256.Sum256(raw)
	def.SHA256 = hex.EncodeToString(sum[:])
	return def, nil
}

func decodeDefinition(raw []byte) (file, error) {
	var f file
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&f) != nil {
		return file{}, refuse(`the file must be one JSON object with only the fields "name", "command", "cwd", "env", "pass_env", "start_timeout_seconds" and "call_timeout_seconds"`)
	}
	if _, tokErr := dec.Token(); tokErr != io.EOF {
		return file{}, refuse("the file must hold one JSON object and nothing else")
	}
	return f, nil
}

// DefinitionForUpload leaves pass_env resolution to the destination runtime.
func DefinitionForUpload(path string) ([]byte, error) {
	raw, err := readOwned(path)
	if err != nil {
		return nil, err
	}
	f, err := decodeDefinition(raw)
	if err != nil {
		return nil, err
	}
	f.PassEnv = nil
	if _, err = f.validate(); err != nil {
		return nil, err
	}
	return raw, nil
}

// checkOutsideWorkspace compares directory identities, not path spelling:
// differently cased or normalized paths can name the same workspace.
func checkOutsideWorkspace(workspace, resolved string) error {
	ws, err := os.Stat(workspace)
	if err != nil || !ws.IsDir() {
		return refuse("the workspace cannot be resolved")
	}
	for dir := filepath.Dir(resolved); ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		if err != nil {
			return refuse("the file's location cannot be verified")
		}
		if os.SameFile(info, ws) {
			return refuse("the file is inside the workspace; keep it outside, where the workspace cannot change it")
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}

// readOwned reads a regular file that passes the ownership check, checked
// before opening, so that a FIFO never blocks, and again on the open file.
func readOwned(path string) ([]byte, error) {
	before, err := os.Stat(path)
	if err != nil {
		return nil, refuse("the file cannot be read")
	}
	if !before.Mode().IsRegular() {
		return nil, refuse("the file is not a regular file")
	}
	f, err := os.Open(path) //nolint:gosec // G304: the user names this file with --mcp-server.
	if err != nil {
		return nil, refuse("the file cannot be read")
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	switch {
	case err != nil:
		return nil, refuse("the file cannot be read")
	case !info.Mode().IsRegular():
		return nil, refuse("the file is not a regular file")
	case info.Size() > MaxDefinitionBytes:
		return nil, refuse("the file is larger than %d bytes", MaxDefinitionBytes)
	}
	if ownerErr := checkOwner(info); ownerErr != nil {
		return nil, ownerErr
	}
	raw, err := io.ReadAll(io.LimitReader(f, MaxDefinitionBytes+1))
	if err != nil || len(raw) > MaxDefinitionBytes {
		return nil, refuse("the file cannot be read within %d bytes", MaxDefinitionBytes)
	}
	return raw, nil
}

func (f file) validate() (Definition, error) {
	if f.Name == nil || !serverName.MatchString(*f.Name) {
		return Definition{}, refuse(`"name" must be 1 to 32 characters of a-z, 0-9, "_" or "-", starting with a letter or digit`)
	}
	def := Definition{Name: *f.Name, StartTimeout: DefaultStartTimeout, CallTimeout: DefaultCallTimeout}
	if len(f.Command) == 0 || len(f.Command) > maxCommandArgs || !filepath.IsAbs(f.Command[0]) {
		return Definition{}, refuse(`"command" must be an array of 1 to %d strings whose first is the absolute path of the server program`, maxCommandArgs)
	}
	for _, arg := range f.Command {
		if !plain(arg) {
			return Definition{}, refuse(`"command" holds an argument that is too long or contains a NUL byte`)
		}
	}
	def.Command = f.Command
	if f.Cwd != "" && (!filepath.IsAbs(f.Cwd) || !plain(f.Cwd)) {
		return Definition{}, refuse(`"cwd" must be an absolute directory path`)
	}
	def.Cwd = f.Cwd
	if f.Tools != nil {
		// Refused rather than ignored, so that nobody relies on a list
		// that no longer limits anything.
		return Definition{}, refuse(`"tools" is not supported: the server decides which of its tools may run; remove the field`)
	}
	var err error
	if def.Env, err = environment(f.Env, f.PassEnv); err != nil {
		return Definition{}, err
	}
	if def.StartTimeout, err = seconds("start_timeout_seconds", f.StartTimeoutSeconds, DefaultStartTimeout, MaxStartTimeout); err != nil {
		return Definition{}, err
	}
	if def.CallTimeout, err = seconds("call_timeout_seconds", f.CallTimeoutSeconds, DefaultCallTimeout, MaxCallTimeout); err != nil {
		return Definition{}, err
	}
	return def, nil
}

// plain reports whether s can be an argument, path or value: bounded and
// free of NUL bytes.
func plain(s string) bool {
	return len(s) <= maxValueBytes && strings.IndexByte(s, 0) < 0
}

// environment builds the server's whole environment: a fixed PATH, the
// literal values of env, and the invoker's variables named by pass.
func environment(env map[string]string, pass []string) ([]string, error) {
	if len(env)+len(pass) > maxEnvEntries {
		return nil, refuse(`"env" and "pass_env" may name at most %d variables together`, maxEnvEntries)
	}
	vars := map[string]string{"PATH": serverPATH}
	for k, v := range env {
		if !envName.MatchString(k) || !plain(v) {
			return nil, refuse(`"env" must map variable names to values of at most %d bytes without NUL bytes`, maxValueBytes)
		}
		vars[k] = v
	}
	for _, k := range pass {
		if !envName.MatchString(k) {
			return nil, refuse(`"pass_env" must list variable names`)
		}
		if _, dup := env[k]; dup {
			return nil, refuse(`"pass_env" names a variable that "env" already sets`)
		}
		v, ok := os.LookupEnv(k)
		if !ok {
			return nil, refuse(`"pass_env" names a variable that is not set in this environment`)
		}
		vars[k] = v
	}
	out := make([]string, 0, len(vars))
	for k, v := range vars {
		out = append(out, k+"="+v)
	}
	slices.Sort(out)
	return out, nil
}

func seconds(field string, v *int, def, limit time.Duration) (time.Duration, error) {
	if v == nil {
		return def, nil
	}
	if *v < 1 || *v > int(limit/time.Second) {
		return 0, refuse(`%q must be an integer from 1 to %d`, field, int(limit/time.Second))
	}
	return time.Duration(*v) * time.Second, nil
}
