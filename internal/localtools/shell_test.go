//go:build darwin || linux

package localtools_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/cheetahbyte/project-callosum/internal/localtools"
	"github.com/cheetahbyte/project-callosum/internal/loginshell"
)

type shellResult struct {
	Status    string `json:"status"`
	ExitCode  *int   `json:"exit_code"`
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	Truncated bool   `json:"truncated"`
}

func openN(t *testing.T, dir string) *localtools.Workspace {
	t.Helper()
	ws, err := localtools.OpenNative(dir)
	if err != nil {
		t.Fatalf("OpenNative: %v", err)
	}
	closeOnCleanup(t, ws)
	return ws
}

func shellCtx(ctx context.Context, t *testing.T, ws *localtools.Workspace, args any) (shellResult, string) {
	t.Helper()
	b, _ := json.Marshal(args)
	out, err := ws.Call(ctx, "shell", b)
	if err != nil {
		t.Fatalf("shell %s: %v", b, err)
	}
	var r shellResult
	dec := json.NewDecoder(strings.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		t.Fatalf("shell result is not JSON: %v: %q", err, out)
	}
	return r, out
}

func shell(t *testing.T, ws *localtools.Workspace, args any) shellResult {
	t.Helper()
	r, _ := shellCtx(context.Background(), t, ws, args)
	return r
}

func wantExit(t *testing.T, r shellResult, code int) {
	t.Helper()
	if r.Status != "exited" || r.ExitCode == nil || *r.ExitCode != code {
		t.Fatalf("result = %+v, want exited with code %d", r, code)
	}
}

func TestShellRequiresNativeGrant(t *testing.T) {
	dir := t.TempDir()
	args := `{"command":"touch ran"}`
	wantErr(t, open(t, dir), "shell", args, "unknown tool")
	wantErr(t, openW(t, dir), "shell", args, "unknown tool")
	wantNames(t, dir)
}

func TestShellRunsCommandInWorkspace(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "sub", "f.txt"), "hello")
	ws := openN(t, dir)

	r := shell(t, ws, map[string]any{"command": `printf 'out "q"'; printf err >&2; exit 3`})
	wantExit(t, r, 3)
	if r.Stdout != `out "q"` || r.Stderr != "err" || r.Truncated {
		t.Fatalf("result = %+v", r)
	}

	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	r = shell(t, ws, map[string]any{"command": "pwd -P"})
	wantExit(t, r, 0)
	if got := strings.TrimSpace(r.Stdout); got != resolved {
		t.Errorf("default cwd = %q, want %q", got, resolved)
	}
	r = shell(t, ws, map[string]any{"command": "cat f.txt", "cwd": "sub"})
	wantExit(t, r, 0)
	if r.Stdout != "hello" {
		t.Errorf("stdout in cwd sub = %q", r.Stdout)
	}

	mustMutate(t, ws, "write", map[string]any{"path": "new.txt", "content": "x"})
	wantErr(t, ws, "nope", `{}`, "list, read, find, grep, write, edit and shell")
}

func TestShellFindsToolsFromTheLoginShell(t *testing.T) {
	home, tools := t.TempDir(), t.TempDir()
	executable := func(path, script string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil { //nolint:gosec // G306: the fake has to run
			t.Fatal(err)
		}
	}
	executable(filepath.Join(tools, "managed-tool"), "echo found")
	fake := filepath.Join(home, "shell")
	executable(fake, `export PATH="`+tools+`:/usr/bin:/bin" SOMA_TOKEN=login-token; eval "$4"`)
	before := loginshell.Default
	loginshell.Default = &loginshell.Source{Shell: func(context.Context) string { return fake }, Home: func() string { return home }, Timeout: loginshell.Timeout}
	t.Cleanup(func() { loginshell.Default = before })
	t.Setenv("PROJECT_SETTING", "inherited")
	t.Setenv("SOMA_TOKEN", "host-token")
	t.Setenv("CALLOSUM_HOME", "/host-private")
	t.Setenv("CALLOSUM_AGENT_SHELL", "0")

	ws := openN(t, t.TempDir())
	r := shell(t, ws, map[string]any{"command": "managed-tool; env"})
	wantExit(t, r, 0)
	for _, want := range []string{"found\n", "PROJECT_SETTING=inherited\n", "CALLOSUM_AGENT_SHELL=1\n", "TERM=dumb\n"} {
		if !strings.Contains(r.Stdout, want) {
			t.Errorf("no %q in:\n%s", want, r.Stdout)
		}
	}
	for _, private := range []string{"SOMA_TOKEN", "-token", "CALLOSUM_HOME"} {
		if strings.Contains(r.Stdout, private) {
			t.Errorf("%q reached the command", private)
		}
	}

	argv, dir, env, err := ws.Background(t.Context(), "managed-tool", "")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), argv[0], argv[1:]...) //nolint:gosec // G204: the launcher under test
	cmd.Dir, cmd.Env = dir, env
	if out, err := cmd.Output(); err != nil || string(out) != "found\n" {
		t.Errorf("background: %q %v", out, err)
	}
}

func TestShellWithholdsCredentialsRedactsKnownSecretsAndAllowsPassEnv(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-withheld-secret-9999")
	t.Setenv("GH_TOKEN", "ghp-opted-in-token-1234")
	t.Setenv("SHORT_KEY", "1234")
	t.Setenv("SSH_AUTH_SOCK", "/tmp/agent.sock")

	ws, err := localtools.OpenRuntime(t.TempDir(), localtools.ShellProtection{
		PassEnv:       []string{"GH_TOKEN", "SOMA_TOKEN"},
		RedactSecrets: []string{"runtime-soma-token-7777"},
	})
	if err != nil {
		t.Fatalf("OpenRuntime: %v", err)
	}
	closeOnCleanup(t, ws)

	r := shell(t, ws, map[string]any{
		"command": `env; printf 'leaked=%s soma=%s short=%s\n' 'sk-withheld-secret-9999' 'runtime-soma-token-7777' '1234'; printf 'err=%s\n' 'sk-withheld-secret-9999' >&2`,
	})
	wantExit(t, r, 0)
	for _, want := range []string{
		"GH_TOKEN=ghp-opted-in-token-1234\n",
		"SSH_AUTH_SOCK=/tmp/agent.sock\n",
		"leaked=[redacted] soma=[redacted] short=1234\n",
	} {
		if !strings.Contains(r.Stdout, want) {
			t.Errorf("missing %q in stdout:\n%s", want, r.Stdout)
		}
	}
	for _, leaked := range []string{"OPENAI_API_KEY", "sk-withheld-secret-9999", "runtime-soma-token-7777"} {
		if strings.Contains(r.Stdout, leaked) || strings.Contains(r.Stderr, leaked) {
			t.Errorf("%q leaked in output (stdout=%q stderr=%q)", leaked, r.Stdout, r.Stderr)
		}
	}
	if !strings.Contains(r.Stderr, "err=[redacted]\n") {
		t.Errorf("stderr = %q, want redacted value", r.Stderr)
	}
}

func TestShellStdinIsClosed(t *testing.T) {
	ws := openN(t, t.TempDir())
	r := shell(t, ws, map[string]any{"command": "cat; echo done", "timeout_seconds": 5})
	wantExit(t, r, 0)
	if r.Stdout != "done\n" {
		t.Errorf("stdout = %q", r.Stdout)
	}
}

func TestShellRejectsInvalidArguments(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "f.txt"), "x")
	ws := openN(t, dir)
	for _, tc := range []struct{ args, contains string }{
		{`{}`, "command is required"},
		{`{"command":""}`, "command is required"},
		{`{"command":"true","extra":1}`, "want a JSON object"},
		{`{"command":"true","timeout_seconds":1.5}`, "want a JSON object"},
		{`{"command":"true","cwd":"missing"}`, "not found"},
		{`{"command":"true","cwd":"f.txt"}`, "not a directory"},
		{`{"command":"true","cwd":".."}`, "outside the workspace"},
		{fmt.Sprintf(`{"command":"true","cwd":%q}`, dir), "outside the workspace"},
	} {
		wantErr(t, ws, "shell", tc.args, tc.contains, dir)
	}
}

func TestShellTimeoutRange(t *testing.T) {
	dir := t.TempDir()
	ws := openN(t, dir)
	for _, s := range []int{1, 121, 1800} {
		r := shell(t, ws, map[string]any{"command": "echo ok", "timeout_seconds": s})
		wantExit(t, r, 0)
		if r.Stdout != "ok\n" {
			t.Errorf("timeout_seconds %d: stdout = %q", s, r.Stdout)
		}
	}
	for _, s := range []string{"0", "-1", "1801", "9223372036854775807"} {
		args := `{"command":"touch ran","timeout_seconds":` + s + `}`
		wantErr(t, ws, "shell", args, "timeout_seconds must be between 1 and 1800")
	}
	wantNames(t, dir)
}

var omittedMarker = regexp.MustCompile(`\n\[\.\.\. (\d+) bytes omitted \.\.\.\]\n`)

func TestShellKeepsHeadAndTailOfLongOutput(t *testing.T) {
	ws := openN(t, t.TempDir())
	const first, last = "FIRST-LINE\n", "LAST-LINE\n"
	for _, tc := range []struct {
		name, filler string
		size         int
	}{
		{"ascii", "yes filler | head -c 500000", 500000},
		// NUL expands to six bytes when escaped, quote and backslash to two.
		{"escaped", `head -c 200000 /dev/zero; yes '"\' | head -c 200000`, 400000},
		// Lines of 2-, 3- and 4-byte runes put buffer edges inside runes.
		{"multibyte", "yes 'é€😀' | head -n 40000", 40000 * len("é€😀\n")},
	} {
		cmd := "printf '" + first + "'; " + tc.filler + "; printf '" + last + "'"
		r, out := shellCtx(context.Background(), t, ws, map[string]any{"command": cmd})
		wantExit(t, r, 0)
		if len(out) > localtools.MaxShellResultBytes {
			t.Errorf("%s: result is %d bytes", tc.name, len(out))
		}
		if !r.Truncated || r.Stderr != "" {
			t.Errorf("%s: truncated=%v stderr=%q", tc.name, r.Truncated, r.Stderr)
		}
		// JSON encoding would hide invalid UTF-8 as U+FFFD, so look for that.
		if strings.ContainsRune(r.Stdout, utf8.RuneError) {
			t.Errorf("%s: stdout has a split rune", tc.name)
		}
		if !strings.HasPrefix(r.Stdout, first) || !strings.HasSuffix(r.Stdout, last) {
			t.Errorf("%s: stdout lacks the first or last line: %.40q ... %.40q", tc.name, r.Stdout, r.Stdout[max(0, len(r.Stdout)-40):])
		}
		markers := omittedMarker.FindAllStringSubmatch(r.Stdout, -1)
		if len(markers) != 1 {
			t.Fatalf("%s: stdout has %d omitted markers, want 1", tc.name, len(markers))
		}
		omitted, _ := strconv.Atoi(markers[0][1])
		kept := len(r.Stdout) - len(markers[0][0])
		if total := len(first) + tc.size + len(last); kept+omitted != total {
			t.Errorf("%s: kept %d + omitted %d bytes, want %d in all", tc.name, kept, omitted, total)
		}
	}
}

func TestShellReturnsOutputThatFitsUnchanged(t *testing.T) {
	ws := openN(t, t.TempDir())
	r := shell(t, ws, map[string]any{"command": "yes 'abc€' | head -n 3500; yes err | head -n 3 >&2"})
	wantExit(t, r, 0)
	if r.Stdout != strings.Repeat("abc€\n", 3500) || r.Stderr != "err\nerr\nerr\n" || r.Truncated {
		t.Errorf("result changed: truncated=%v len(stdout)=%d stderr=%q", r.Truncated, len(r.Stdout), r.Stderr)
	}
}

func TestShellBoundsOutput(t *testing.T) {
	ws := openN(t, t.TempDir())
	for _, cmd := range []string{
		// NUL bytes and invalid UTF-8 inflate the most when escaped.
		"head -c 200000 /dev/zero; head -c 200000 /dev/zero >&2",
		`yes '"\' | head -c 1000000; printf '\377\001<&>' | head -c 300000 >&2`,
		"yes",
	} {
		r, out := shellCtx(context.Background(), t, ws, map[string]any{"command": cmd, "timeout_seconds": 2})
		if len(out) >= 64<<10 {
			t.Errorf("%s: result is %d bytes", cmd, len(out))
		}
		if !r.Truncated || r.Stdout == "" {
			t.Errorf("%s: want truncated non-empty stdout, got truncated=%v len=%d", cmd, r.Truncated, len(r.Stdout))
		}
		if n := len(omittedMarker.FindAllString(r.Stdout, -1)); n != 1 {
			t.Errorf("%s: stdout has %d omitted markers, want 1", cmd, n)
		}
	}
}

func TestShellTimeoutStopsProcessGroup(t *testing.T) {
	dir := t.TempDir()
	ws := openN(t, dir)
	start := time.Now()
	// The background child keeps the output pipes open.
	r := shell(t, ws, map[string]any{
		"command":         "sleep 60 & echo $! > child; echo started; wait",
		"timeout_seconds": 1,
	})
	if r.Status != "timeout" || r.ExitCode != nil {
		t.Fatalf("result = %+v, want timeout without exit code", r)
	}
	if r.Stdout != "started\n" {
		t.Errorf("stdout = %q", r.Stdout)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("timeout took %v", d)
	}
	wantGone(t, filepath.Join(dir, "child"))
}

func wantGone(t *testing.T, pidFile string) {
	t.Helper()
	b, err := os.ReadFile(pidFile) //nolint:gosec // Path belongs to the test fixture.
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	for range 50 {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Errorf("child %d still running", pid)
}

func waitFile(t *testing.T, path string) {
	t.Helper()
	for range 500 {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s never appeared", path)
}

func TestShellCancellation(t *testing.T) {
	dir := t.TempDir()
	ws := openN(t, dir)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		waitFile(t, filepath.Join(dir, "child"))
		cancel()
	}()
	start := time.Now()
	// Publish the PID atomically: cancelling as soon as the shell creates
	// the redirection target can kill it before echo writes the PID.
	r, _ := shellCtx(ctx, t, ws, map[string]any{"command": "sleep 60 & echo $! > child.tmp && mv child.tmp child; wait"})
	if r.Status != "cancelled" || r.ExitCode != nil {
		t.Fatalf("result = %+v, want cancelled without exit code", r)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("cancellation took %v", d)
	}
	wantGone(t, filepath.Join(dir, "child"))

	b, _ := json.Marshal(map[string]any{"command": "touch late"})
	if _, err := ws.Call(ctx, "shell", b); err == nil || !strings.Contains(err.Error(), "cancelled") {
		t.Errorf("cancelled call error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "late")); err == nil {
		t.Error("cancelled call ran its command")
	}
}

func TestShellReportsLaunchFailure(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ws")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ws := openN(t, dir)
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	r := shell(t, ws, map[string]any{"command": "true"})
	if r.Status != "launch_failed" || r.ExitCode != nil {
		t.Fatalf("result = %+v, want launch_failed without exit code", r)
	}
}

func TestShellHoldsWriterSlot(t *testing.T) {
	dir := t.TempDir()
	ws := openN(t, dir)
	if other, err := localtools.OpenExclusive(dir); err == nil {
		_ = other.Close()
		t.Fatal("exclusive workspace opened beside a native one")
	}

	done := make(chan shellResult)
	go func() {
		done <- shell(t, ws, map[string]any{"command": "touch started; sleep 1; echo shell > f.txt"})
	}()
	waitFile(t, filepath.Join(dir, "started"))
	b, _ := json.Marshal(map[string]any{"path": "f.txt", "content": "write"})
	if _, err := call(t, ws, "write", string(b)); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("write during shell: %v", err)
	}
	wantExit(t, <-done, 0)

	// Keep the output pipes open outside the group killed by Close. Publish
	// the PID only after leaving the group, so Close cannot race the child.
	command := `set -m; sh -c 'echo $$ > child; exec sleep 60' & wait`
	if runtime.GOOS == "linux" {
		// Debian's noninteractive dash disables job control without a TTY.
		command = `setsid sh -c 'echo $$ > child; exec sleep 60' & wait`
	}
	go func() {
		done <- shell(t, ws, map[string]any{"command": command})
	}()
	child := filepath.Join(dir, "child")
	waitFile(t, child)
	t.Cleanup(func() {
		if b, err := os.ReadFile(child); err == nil { //nolint:gosec // Path belongs to the test fixture.
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL) // ESRCH if it already exited
			}
		}
	})
	start := time.Now()
	if err := ws.Close(); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < time.Second || d > 10*time.Second {
		t.Errorf("Close took %v, want it to wait for the reap", d)
	}
	if r := <-done; r.Status != "cancelled" {
		t.Errorf("result after Close = %+v", r)
	}
	openW(t, dir)
}
