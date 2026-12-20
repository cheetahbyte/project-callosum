//go:build darwin || linux

package hosted

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func listenErr(t *testing.T, path, want string) {
	t.Helper()
	h, err := Listen(Options{SocketPath: path, Run: newFake().run})
	if err == nil {
		_ = h.Close()
		t.Fatalf("Listen(%s) succeeded, want an error containing %q", path, want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Errorf("Listen error = %q, want it to contain %q", err, want)
	}
}

func TestSocketIsPrivate(t *testing.T) {
	dir := filepath.Join(shortDir(t), "new")
	h := newHarness(t, Options{SocketPath: filepath.Join(dir, "h.sock"), Run: newFake().run})

	fi, err := os.Lstat(h.path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Type() != os.ModeSocket || fi.Mode().Perm() != 0o600 {
		t.Errorf("socket mode = %v, want a 0600 socket", fi.Mode())
	}
	di, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Errorf("created directory mode = %v, want 0700", di.Mode().Perm())
	}
	wantError(t, h.do(http.MethodGet, "/v1/runs/x", nil), http.StatusNotFound, "unknown_run")
}

func TestUnsafeSocketDirectoriesAreRefused(t *testing.T) {
	t.Run("group accessible", func(t *testing.T) {
		dir := shortDir(t)
		if err := os.Chmod(dir, 0o750); err != nil { //nolint:gosec // the test makes the directory group-accessible on purpose
			t.Fatal(err)
		}
		listenErr(t, filepath.Join(dir, "h.sock"), "accessible to other users")
		if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o750 {
			t.Errorf("directory changed: %v, %v", fi.Mode(), err)
		}
	})
	t.Run("symbolic link", func(t *testing.T) {
		base := shortDir(t)
		target := filepath.Join(base, "real")
		if err := os.Mkdir(target, 0o700); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(base, "link")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		listenErr(t, filepath.Join(link, "h.sock"), "not a directory")
	})
	t.Run("missing parent", func(t *testing.T) {
		listenErr(t, filepath.Join(shortDir(t), "a", "b", "h.sock"), "cannot create the socket directory")
	})
}

func TestInvalidSocketPathsAreRefused(t *testing.T) {
	listenErr(t, "relative/h.sock", "must be absolute")
	listenErr(t, "/tmp/"+strings.Repeat("a", 100)+".sock", "over the limit")
	_, err := Listen(Options{SocketPath: filepath.Join(shortDir(t), "h.sock")})
	if err == nil {
		t.Error("Listen without a RunFunc succeeded")
	}
}

func TestNonSocketAtThePathIsRefused(t *testing.T) {
	path := filepath.Join(shortDir(t), "h.sock")
	if err := os.WriteFile(path, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	listenErr(t, path, "is not a socket")
	if b, err := os.ReadFile(path); err != nil || string(b) != "keep me" { //nolint:gosec // the test's own temporary file
		t.Errorf("file changed: %q, %v", b, err)
	}
}

func TestOneHostPerSocket(t *testing.T) {
	path := filepath.Join(shortDir(t), "h.sock")
	first, err := Listen(Options{SocketPath: path, Run: newFake().run})
	if err != nil {
		t.Fatal(err)
	}
	listenErr(t, path, "another host is already serving this socket")
	if _, err = os.Lstat(path); err != nil {
		t.Errorf("the live host's socket was touched: %v", err)
	}
	if err = first.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("socket after Close: %v", err)
	}
	second, err := Listen(Options{SocketPath: path, Run: newFake().run})
	if err != nil {
		t.Fatalf("Listen after Close: %v", err)
	}
	if err := second.Close(); err != nil {
		t.Error(err)
	}
}

func TestStaleSocketIsReplaced(t *testing.T) {
	path := filepath.Join(shortDir(t), "h.sock")
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	ul, ok := ln.(*net.UnixListener)
	if !ok {
		t.Fatalf("listener is %T", ln)
	}
	ul.SetUnlinkOnClose(false)
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, Options{SocketPath: path, Run: newFake().run})
	wantError(t, h.do(http.MethodGet, "/v1/runs/x", nil), http.StatusNotFound, "unknown_run")
}

func TestServeOnce(t *testing.T) {
	path := filepath.Join(shortDir(t), "h.sock")
	h, err := Listen(Options{SocketPath: path, Run: newFake().run})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := h.Serve(ctx); err != nil {
		t.Errorf("Serve = %v", err)
	}
	if err := h.Serve(ctx); err == nil {
		t.Error("second Serve succeeded")
	}
}
