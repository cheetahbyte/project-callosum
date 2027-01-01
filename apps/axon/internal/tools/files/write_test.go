package files

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

func TestWriteChangeCarriesResolvedPath(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	dir, other := t.TempDir(), t.TempDir()
	target := filepath.Join(other, "real.txt")
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "out")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}
	r := (writeTool{}).Run(context.Background(), core.ToolEnv{Cwd: dir}, []byte(`{"path":"out","content":"x"}`))
	if r.IsError || r.Change == nil {
		t.Fatalf("result = %+v", r)
	}
	if r.Change.Path != link || r.Change.Written != resolved {
		t.Fatalf("change = %+v; want path %q written %q", r.Change, link, resolved)
	}
}

func TestWriteIdenticalContentReportsNoChange(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("same"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := (writeTool{}).Run(context.Background(), core.ToolEnv{Cwd: dir}, []byte(`{"path":"file","content":"same"}`))
	if r.IsError || r.Change != nil {
		t.Fatalf("result = %+v", r)
	}
}

func TestWriteOverUnreadableFileReportsChange(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read the file")
	}
	t.Setenv("AXON_HOME", t.TempDir())
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	if err := os.WriteFile(path, []byte("a"), 0o200); err != nil {
		t.Fatal(err)
	}
	r := (writeTool{}).Run(context.Background(), core.ToolEnv{Cwd: dir}, []byte(`{"path":"file","content":"b"}`))
	if r.IsError || r.Change == nil || !r.Change.LineCountsUnknown {
		t.Fatalf("result = %+v", r)
	}
}
