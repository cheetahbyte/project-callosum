package computercli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestComputerCannotExposeItsIdentityDirectory(t *testing.T) {
	root := shortTempDir(t)
	state := filepath.Join(root, "identity")
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "exposed")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	_, diag, code := call(t, "", "computer", "serve", "--state", state, "--workspace", "unsafe="+alias)
	if code == 0 || !strings.Contains(diag, "must not overlap") {
		t.Fatalf("overlapping Workspace: exit %d: %s", code, diag)
	}
}

func TestComputerCannotExposeIdentityThroughCaseAlias(t *testing.T) {
	root := shortTempDir(t)
	workspace := filepath.Join(root, "Workspace")
	state := filepath.Join(workspace, "identity")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "WORKSPACE")
	if _, err := os.Stat(alias); os.IsNotExist(err) {
		t.Skip("case-sensitive test filesystem")
	} else if err != nil {
		t.Fatal(err)
	}
	_, diag, code := call(t, "", "computer", "serve", "--state", state, "--workspace", "unsafe="+alias)
	if code == 0 || !strings.Contains(diag, "must not overlap") {
		t.Fatalf("overlapping Workspace: exit %d: %s", code, diag)
	}
}

func TestServeRequiresAnExplicitListener(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	var diag bytes.Buffer
	if code := run(t.Context(), []string{"runtime", "serve", "--state", state}, strings.NewReader(""), io.Discard, &diag); code != 2 || !strings.Contains(diag.String(), "--listen") {
		t.Fatalf("without --listen: exit %d: %s", code, &diag)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatalf("state touched without a listener: %v", err)
	}
}
