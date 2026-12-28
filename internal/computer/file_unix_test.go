//go:build unix

package computer

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestFileRefusesNamedPipe(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, c := fileTestServe(t, dir, nil)
	if out := c.do(t, "op", CapFile, "proj", `{"path":"pipe"}`); out.Status != StatusFailed || out.Result != nil {
		t.Errorf("named pipe: %+v", out)
	}
}

func TestFileRefusesHardLinkToPrivateState(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	state := filepath.Join(home, ".callosum")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	private := filepath.Join(state, "data")
	fileTestWrite(t, private, []byte("fixture"))
	if err := os.Link(private, filepath.Join(home, "shared")); err != nil {
		t.Fatal(err)
	}
	_, c := fileTestServe(t, home, nil)
	if out := c.do(t, "op", CapFile, "proj", `{"path":"shared"}`); out.Status != StatusFailed || out.Result != nil {
		t.Fatal("served a hard link to private data")
	}
}
