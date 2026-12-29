// Package mcp is a small Model Context Protocol client for one server that
// the user defines in a file of their own: a program spoken to over stdio,
// or an address spoken to over Streamable HTTP.
//
// LoadDefinition reads and validates that file; nothing is started. New
// returns a Client that launches or contacts the server only when a tool call
// first needs it. A program runs in its own process group, with only the
// environment the definition names, and is never restarted:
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
	"net"
	"net/http"
	"net/url"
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

	maxCommandArgs     = 64
	maxEnvEntries      = 64
	maxValueBytes      = 4 << 10
	maxHeaderNameBytes = 128
	homePrefix         = "~/"
)

// Fields a DefinitionError can name.
const (
	FieldName    = "name"
	FieldCommand = "command"
	FieldURL     = "url"
	FieldHeaders = "headers"
	FieldEnv     = "env"
)

// serverPATH is the only variable a server with an absolute command gets that
// its definition does not name. It holds no secret.
const serverPATH = "/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin"

var (
	serverName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	envName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	headerName = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")
)

// reservedHeaders are set by this client, or would change how a message is
// framed or whether it may be sent twice.
var reservedHeaders = []string{
	"accept", "accept-encoding", "connection", "content-length", "content-type", "expect", "host",
	"idempotency-key", "keep-alive", "last-event-id", "mcp-protocol-version", "mcp-session-id",
	"proxy-authorization", "proxy-connection", "te", "trailer", "transfer-encoding", "upgrade", "x-idempotency-key",
}

// Definition is a validated server definition.
type Definition struct {
	Name string
	// Command is empty for a server with a URL. Command[0] is an absolute
	// path, a path below the home directory that starts with "~/", or a
	// program name.
	Command []string
	URL     string
	Headers http.Header
	// Cwd is the server's working directory; empty means a new, empty
	// temporary directory that Close removes.
	Cwd string
	// Env is the server's whole environment as KEY=VALUE, except that PATH
	// is replaced by the login shell's when Command[0] is not absolute and
	// the definition sets none.
	Env          []string
	setsPATH     bool
	StartTimeout time.Duration
	CallTimeout  time.Duration
	// SHA256 is the hex digest of the definition file.
	SHA256 string
}

// DefinitionError is a safe reason a definition was refused. It never
// holds file content. Field names the field at fault, when one is.
type DefinitionError struct{ Reason, Field string }

func (e *DefinitionError) Error() string { return "MCP server definition: " + e.Reason }

func refuse(format string, args ...any) error {
	return &DefinitionError{Reason: fmt.Sprintf(format, args...)}
}

func refuseField(field, format string, args ...any) error {
	return &DefinitionError{Reason: fmt.Sprintf(format, args...), Field: field}
}

// file is the JSON form of a definition.
type file struct {
	Name    *string           `json:"name"`
	Command []string          `json:"command"`
	Cwd     string            `json:"cwd"`
	Env     map[string]string `json:"env"`
	PassEnv []string          `json:"pass_env"`
	URL     *string           `json:"url"`
	Headers map[string]string `json:"headers"`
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
// or, for a server reached over HTTP,
//
//	{"name": "notes", "url": "https://host/mcp", "headers"?: {"Name": "value"},
//	 "start_timeout_seconds"?: 1..60, "call_timeout_seconds"?: 1..120}
//
// A command is an absolute path, a path starting with "~/", or a program name.
// The server's environment is a PATH, env, and the invoker's variables named
// by pass_env, each of which must be set. Nothing else is inherited. Errors
// are *DefinitionError and never quote the file.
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
		return file{}, refuse(`the file must be one JSON object with only the fields "name", "command", "cwd", "env", "pass_env", "url", "headers", "start_timeout_seconds" and "call_timeout_seconds"`)
	}
	if _, tokErr := dec.Token(); tokErr != io.EOF {
		return file{}, refuse("the file must hold one JSON object and nothing else")
	}
	return f, nil
}

// CheckDefinition validates definition bytes before they are stored or sent.
// It resolves no program and reads no variable named by pass_env, which only
// the machine that runs the server can do.
func CheckDefinition(raw []byte) error {
	_, err := check(raw)
	return err
}

// NeedsCurrentHost reports a valid definition that hosts from before HTTP
// servers and program names refuse.
func NeedsCurrentHost(raw []byte) bool {
	def, err := check(raw)
	return err == nil && (def.URL != "" || !filepath.IsAbs(def.Command[0]))
}

func check(raw []byte) (Definition, error) {
	if len(raw) > MaxDefinitionBytes {
		return Definition{}, refuse("the definition is larger than %d bytes", MaxDefinitionBytes)
	}
	f, err := decodeDefinition(raw)
	if err != nil {
		return Definition{}, err
	}
	if f.URL == nil {
		f.PassEnv = nil
	}
	return f.validate()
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
		return Definition{}, refuseField(FieldName, `"name" must be 1 to 32 characters of a-z, 0-9, "_" or "-", starting with a letter or digit`)
	}
	def := Definition{Name: *f.Name, StartTimeout: DefaultStartTimeout, CallTimeout: DefaultCallTimeout}
	if (f.Command != nil) == (f.URL != nil) {
		return Definition{}, refuse(`give exactly one of "command" and "url"`)
	}
	if f.Tools != nil {
		// Refused rather than ignored, so that nobody relies on a list
		// that no longer limits anything.
		return Definition{}, refuse(`"tools" is not supported: the server decides which of its tools may run; remove the field`)
	}
	var err error
	if f.URL != nil {
		err = f.remote(&def)
	} else {
		err = f.program(&def)
	}
	if err != nil {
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

func (f file) program(def *Definition) error {
	if f.Headers != nil {
		return refuseField(FieldHeaders, `"headers" applies only to a "url" server`)
	}
	if len(f.Command) == 0 || len(f.Command) > maxCommandArgs || !launchable(f.Command[0]) {
		return refuseField(FieldCommand, `"command" must be an array of 1 to %d strings whose first is a program name, an absolute path or a path starting with "~/"`, maxCommandArgs)
	}
	for _, arg := range f.Command {
		if !plain(arg) {
			return refuseField(FieldCommand, `"command" holds an argument that is too long or contains a NUL byte`)
		}
	}
	def.Command = f.Command
	if f.Cwd != "" && (!filepath.IsAbs(f.Cwd) || !plain(f.Cwd)) {
		return refuse(`"cwd" must be an absolute directory path`)
	}
	def.Cwd = f.Cwd
	var err error
	def.Env, err = environment(f.Env, f.PassEnv)
	_, set := f.Env["PATH"]
	def.setsPATH = set || slices.Contains(f.PassEnv, "PATH")
	return err
}

func launchable(program string) bool {
	switch {
	case filepath.IsAbs(program):
		return true
	case strings.HasPrefix(program, homePrefix):
		return len(program) > len(homePrefix)
	}
	return program != "" && program != "." && program != ".." &&
		!strings.ContainsRune(program, '/') && !strings.ContainsRune(program, os.PathSeparator)
}

func (f file) remote(def *Definition) error {
	if f.Cwd != "" || f.Env != nil || f.PassEnv != nil {
		return refuseField(FieldURL, `"cwd", "env" and "pass_env" apply only to a "command" server`)
	}
	raw := *f.URL
	if !plain(raw) {
		return refuseField(FieldURL, `"url" is longer than %d bytes or contains a NUL byte`, maxValueBytes)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.Hostname() == "" || u.Scheme != "https" && u.Scheme != "http" || strings.ContainsRune(raw, ' ') {
		return refuseField(FieldURL, `"url" must be an absolute https address`)
	}
	if u.User != nil {
		return refuseField(FieldURL, `"url" must not hold a user name or password; send a header instead`)
	}
	if strings.ContainsRune(raw, '#') {
		return refuseField(FieldURL, `"url" must not hold a fragment`)
	}
	if u.Scheme == "http" && !loopback(u.Hostname()) {
		return refuseField(FieldURL, `"url" must use https; http is allowed only for this machine's loopback address`)
	}
	def.URL = raw
	if def.Headers, err = headers(f.Headers); err != nil {
		return err
	}
	return nil
}

func loopback(host string) bool {
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}

func headers(given map[string]string) (http.Header, error) {
	if len(given) > maxEnvEntries {
		return nil, refuseField(FieldHeaders, `"headers" may name at most %d headers`, maxEnvEntries)
	}
	out, seen := http.Header{}, map[string]bool{}
	for name, value := range given {
		lower := strings.ToLower(name)
		switch {
		case len(name) > maxHeaderNameBytes || !headerName.MatchString(name):
			return nil, refuseField(FieldHeaders, `"headers" holds a name that is not an HTTP header name`)
		case slices.Contains(reservedHeaders, lower):
			return nil, refuseField(FieldHeaders, `"headers" names a header that Callosum sets itself`)
		case seen[lower]:
			return nil, refuseField(FieldHeaders, `"headers" names the same header twice`)
		case !plain(value) || strings.ContainsFunc(value, func(r rune) bool { return r < ' ' && r != '\t' || r == 0x7f }):
			return nil, refuseField(FieldHeaders, `"headers" holds a value longer than %d bytes or with a control character`, maxValueBytes)
		}
		seen[lower] = true
		out.Set(name, value)
	}
	return out, nil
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
		return nil, refuseField(FieldEnv, `"env" and "pass_env" may name at most %d variables together`, maxEnvEntries)
	}
	vars := map[string]string{"PATH": serverPATH}
	for k, v := range env {
		if !envName.MatchString(k) || !plain(v) {
			return nil, refuseField(FieldEnv, `"env" must map variable names to values of at most %d bytes without NUL bytes`, maxValueBytes)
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
