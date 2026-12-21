package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdapterRefusesPublicTokenFileWithoutLoggingIt(t *testing.T) {
	dir := t.TempDir()
	token := strings.Repeat("12", 32)
	path := filepath.Join(dir, "token")
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil { //nolint:gosec // G302: deliberately unsafe mode on a synthetic credential.
		t.Fatal(err)
	}
	var out, diag strings.Builder
	err := serve(t.Context(), []string{"--listen", "127.0.0.1:0", "--socket", filepath.Join(dir, "h.sock"), "--token-file", path}, &out, &diag)
	if err == nil || !strings.Contains(err.Error(), "no group or other permissions") {
		t.Fatal("adapter did not reject a publicly readable token file")
	}
	if out.Len() != 0 || diag.Len() != 0 || strings.Contains(err.Error(), token) {
		t.Fatal("invalid credentials produced output")
	}
}
