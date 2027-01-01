package rpc

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	somaconfig "github.com/cheetahbyte/soma/pkg/config"
)

func startChdirHub(t *testing.T, enabled bool, provider core.Provider) (context.Context, net.Listener, string) {
	t.Helper()
	root, cwd := t.TempDir(), t.TempDir()
	t.Setenv("AXON_HOME", root)
	t.Setenv("HOME", t.TempDir())
	cfg := &config.Config{Root: root, Config: &somaconfig.Config{Root: root, Providers: map[string]config.ProviderConfig{
		"test": {Name: "test", API: "soma", Models: []config.ModelInfo{{ID: "model"}}},
	}}}
	cfg.Settings.ChangeDirectory = enabled
	cfg.Settings.Search = "builtin"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	hub, err := NewHub(ctx, HubOptions{App: app.Options{Cwd: cwd, Config: cfg, Model: "test/model", Provider: provider}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- hub.Serve(ln) }()
	t.Cleanup(func() {
		cancel()
		_ = awaitDriver(t, done)
	})
	return ctx, ln, cwd
}

func dialChdirHub(ctx context.Context, t *testing.T, ln net.Listener) *Client {
	t.Helper()
	conn, err := (&net.Dialer{}).DialContext(ctx, ln.Addr().Network(), ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	client := NewClient(conn, conn)
	t.Cleanup(func() { _ = client.Close() })
	if _, err := client.Hello(ctx); err != nil {
		t.Fatal(err)
	}
	return client
}

func TestHostedChdirChangesWorkingDirectoryForEveryClient(t *testing.T) {
	ctx, ln, cwd := startChdirHub(t, true, &scriptedProvider{})
	client, watcher := dialChdirHub(ctx, t, ln), dialChdirHub(ctx, t, ln)
	subdir := filepath.Join(cwd, "with spaces")
	if err := os.Mkdir(subdir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := client.Chdir(ctx, "with spaces"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []*Client{client, watcher} {
		n := waitNote(t, c.Notifications(), func(n Notification) bool { return n.Type == "state_changed" })
		if n.StateChanged == nil || n.StateChanged.Cwd != subdir {
			t.Fatalf("state_changed = %+v, want cwd %q", n.StateChanged, subdir)
		}
	}
	st, err := watcher.State(ctx)
	if err != nil || st.Cwd != subdir || st.SessionCwd != cwd {
		t.Fatalf("state cwd = %q, session cwd = %q, error = %v; want %q and %q", st.Cwd, st.SessionCwd, err, subdir, cwd)
	}
}

func TestHostedChdirWithoutAPathReturnsToSessionDirectory(t *testing.T) {
	ctx, ln, cwd := startChdirHub(t, true, &scriptedProvider{})
	client := dialChdirHub(ctx, t, ln)
	if err := client.Chdir(ctx, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := client.Chdir(ctx, ""); err != nil {
		t.Fatal(err)
	}
	st, err := client.State(ctx)
	if err != nil || st.Cwd != cwd || st.SessionCwd != "" {
		t.Fatalf("state cwd = %q, session cwd = %q, error = %v; want %q and empty session cwd", st.Cwd, st.SessionCwd, err, cwd)
	}
}

func TestHostedChdirRejectionsLeaveWorkingDirectoryUnchanged(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		enabled    bool
		target     func(*testing.T) string
	}{
		{"setting disabled", "disabled", false, (*testing.T).TempDir},
		{"directory missing", "operation_failed", true, func(t *testing.T) string { return filepath.Join(t.TempDir(), "missing") }},
		{"path is a file", "operation_failed", true, func(t *testing.T) string {
			path := filepath.Join(t.TempDir(), "file")
			if err := os.WriteFile(path, nil, 0600); err != nil {
				t.Fatal(err)
			}
			return path
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, ln, cwd := startChdirHub(t, tc.enabled, &scriptedProvider{})
			client := dialChdirHub(ctx, t, ln)
			err := client.Chdir(ctx, tc.target(t))
			var rpcErr *Error
			if !errors.As(err, &rpcErr) || rpcErr.Code != tc.code {
				t.Fatalf("Chdir error = %#v, want code %q", err, tc.code)
			}
			st, err := client.State(ctx)
			if err != nil || st.Cwd != cwd {
				t.Fatalf("state cwd = %q, error = %v; want %q", st.Cwd, err, cwd)
			}
		})
	}
}

func TestHostedChdirWaitsForActiveRun(t *testing.T) {
	ctx, ln, _ := startChdirHub(t, true, chdirBlockingProvider{})
	client := dialChdirHub(ctx, t, ln)
	if _, err := client.Prompt(ctx, "hello", nil); err != nil {
		t.Fatal(err)
	}
	err := client.Chdir(ctx, t.TempDir())
	var rpcErr *Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != "busy" {
		t.Fatalf("Chdir during active run = %#v, want busy", err)
	}
}

func TestHostedChdirIsNotAvailableOverStdio(t *testing.T) {
	s := newDriverRuntime(t)
	s.Config.Settings.ChangeDirectory = true
	p := runDriverTest(t, func(context.Context, app.Options) (*sessionRuntime, error) { return s, nil }, nil)
	p.hello()
	p.code(p.request("chdir", `{}`), "unknown_method")
	p.shutdown()
}

type chdirBlockingProvider struct{}

func (chdirBlockingProvider) Stream(ctx context.Context, _ core.Request, _ func(core.Delta)) (core.Message, error) {
	<-ctx.Done()
	return core.Message{}, ctx.Err()
}
