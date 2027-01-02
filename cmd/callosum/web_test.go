//go:build darwin || linux

package main

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestWebStartsOnceAndReplacesAnOlderServer(t *testing.T) {
	bin := sessionBinary(t)
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prefix := t.TempDir()
	exe := filepath.Join(prefix, "bin", "callosum")
	page := filepath.Join(prefix, "share", "callosum", "web")
	if err = os.Mkdir(filepath.Dir(exe), 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.Link(bin, exe); err != nil {
		t.Skip("cannot link the test binary")
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", webAddress)
	if err != nil {
		t.Skip("the web address is in use")
	}
	_ = ln.Close()
	url := "http://" + webAddress
	opener := t.TempDir()
	for _, name := range []string{"open", "xdg-open"} {
		if err = os.WriteFile(filepath.Join(opener, name), []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec // G306: a stand-in program must be executable.
			t.Fatal(err)
		}
	}
	open := func() (string, error) {
		cmd := exec.CommandContext(t.Context(), exe, "web", "open")
		cmd.Env = []string{"CALLOSUM_HOME=" + home, "PATH=" + opener}
		shown, runErr := cmd.CombinedOutput()
		return string(shown), runErr
	}
	if shown, openErr := open(); openErr == nil || !strings.Contains(shown, "install-web.sh") {
		t.Fatalf("without a page = %q, %v", shown, openErr)
	}
	if err = os.MkdirAll(page, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(page, "index.html"), []byte("page"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if info, ok := webInfo(context.Background(), url); ok && info.DataDir == home {
			_ = syscall.Kill(info.PID, syscall.SIGTERM)
		}
	})
	pid := func() int {
		t.Helper()
		if shown, openErr := open(); openErr != nil || !strings.Contains(shown, url) {
			t.Fatalf("open = %q, %v", shown, openErr)
		}
		info, ok := webInfo(t.Context(), url)
		if !ok || info.DataDir != home {
			t.Fatalf("server = %+v, %v", info, ok)
		}
		return info.PID
	}
	first := pid()
	if again := pid(); again != first {
		t.Error("a second open started another server")
	}
	later := time.Now().Add(time.Second)
	if err = os.Chtimes(exe, later, later); err != nil {
		t.Fatal(err)
	}
	if updated := pid(); updated == first {
		t.Error("an updated program kept the older server")
	}
}
