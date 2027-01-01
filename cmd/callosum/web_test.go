package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebRefusesPublicTokenFileWithoutLoggingIt(t *testing.T) {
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
	code := run([]string{"web", "--listen", "127.0.0.1:0", "--socket", filepath.Join(dir, "h.sock"), "--token-file", path}, &out, &diag)
	if code != 1 || !strings.Contains(diag.String(), "no group or other permissions") {
		t.Fatal("adapter did not reject a publicly readable token file")
	}
	if out.Len() != 0 || strings.Contains(diag.String(), token) {
		t.Fatal("refusal exposed the token or wrote to stdout")
	}
}
