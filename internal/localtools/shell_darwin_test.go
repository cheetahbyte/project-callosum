package localtools_test

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

func TestShellProtectsDefaultRuntimeData(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	private := filepath.Join(home, ".callosum")
	state := filepath.Join(private, "state")
	workspace := filepath.Join(private, "workspaces", "checkout")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, state, "private")
	if err := os.Symlink(state, filepath.Join(workspace, "state-alias")); err != nil {
		t.Fatal(err)
	}
	ws := openN(t, workspace)

	for _, command := range []string{
		fmt.Sprintf("/bin/sh -c 'cat \"$1\"' sh %q", state),
		"cat state-alias",
		fmt.Sprintf("printf changed > %q", state),
		fmt.Sprintf("mv %q %q", state, filepath.Join(home, "moved")),
	} {
		wantExit(t, shell(t, ws, map[string]any{"command": "if " + command + "; then exit 9; fi"}), 0)
	}
	r := shell(t, ws, map[string]any{"command": "printf built > output && cat output"})
	wantExit(t, r, 0)
	if r.Stdout != "built" {
		t.Fatalf("workspace output: %+v", r)
	}
}

func TestShellProtectsRuntimeControlWithoutBlockingOtherConnections(t *testing.T) {
	// Use a short socket pathname: macOS limits sockaddr_un.sun_path.
	home, err := os.MkdirTemp("/tmp", "callosum-shell-") //nolint:usetesting // t.TempDir paths can exceed the Unix socket path limit.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("HOME", home)
	private := filepath.Join(home, ".callosum")
	if err = os.Mkdir(private, 0o700); err != nil {
		t.Fatal(err)
	}
	blocked := testShellListener(t, "unix", filepath.Join(private, "control.sock"))
	custom := testShellListener(t, "unix", filepath.Join(home, "custom.sock"))
	allowed := testShellListener(t, "unix", filepath.Join(home, "build.sock"))
	tcp := testShellListener(t, "tcp4", "127.0.0.1:0")
	ws, err := localtools.OpenRuntime(t.TempDir(), localtools.ShellProtection{ControlSocket: custom.Addr().String()})
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, ws)
	for _, ln := range []net.Listener{blocked, custom, allowed, tcp} {
		srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprint(w, "ok")
		})}
		t.Cleanup(func() { _ = srv.Close() })
		go func() { _ = srv.Serve(ln) }()
	}
	command := fmt.Sprintf(`if curl -fsS --max-time 2 --unix-socket %q http://localhost/; then echo private-socket-connected >&2; exit 9; fi
if curl -fsS --max-time 2 --unix-socket %q http://localhost/; then echo custom-socket-connected >&2; exit 9; fi
curl -fsS --max-time 2 --unix-socket %q http://localhost/ && curl -fsS --max-time 2 http://%s/`, blocked.Addr(), custom.Addr(), allowed.Addr(), tcp.Addr())
	r := shell(t, ws, map[string]any{"command": command})
	wantExit(t, r, 0)
}

func testShellListener(t *testing.T, network, address string) net.Listener {
	t.Helper()
	var cfg net.ListenConfig
	ln, err := cfg.Listen(t.Context(), network, address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

func TestShellStartsInAssistantPrivateDirectoryWithoutReadingItsNotes(t *testing.T) {
	data := t.TempDir()
	work := filepath.Join(data, "assistants", "one")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(work, "memory.md"), "private note")
	ws, err := localtools.OpenRuntime(work, localtools.ShellProtection{DataDir: data})
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, ws)
	r := shell(t, ws, map[string]any{"command": "if cat memory.md; then exit 9; fi; pwd -P"})
	wantExit(t, r, 0)
	resolved, err := filepath.EvalSymlinks(work)
	if err != nil {
		t.Fatal(err)
	}
	if r.Stdout != resolved+"\n" {
		t.Fatalf("assistant shell cwd/output: %+v", r)
	}
}
