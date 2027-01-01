package edit

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

func TestAmbiguousEditCanBeRetriedWithReportedContext(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	env := core.ToolEnv{Cwd: t.TempDir()}
	path := filepath.Join(env.Cwd, "source.txt")
	const content = "first\ncall()\nend first\nnot nearby\nsecond\ncall()\nend second\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	r := (tool{}).Run(context.Background(), env, []byte(`{"path":"source.txt","edits":[{"oldText":"not nearby","newText":"changed"},{"oldText":"call()","newText":"retry()"}]}`))
	if !r.IsError || r.Change != nil || len(r.Blocks) != 1 {
		t.Fatalf("result = %+v", r)
	}
	msg := r.Blocks[0].Text
	for _, want := range []string{"found 2 occurrences of edits[1] in source.txt at lines 2, 6.", "1: first\n2: call()\n3: end first", "5: second\n6: call()\n7: end second"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q missing %q", msg, want)
		}
	}
	if strings.Contains(msg, "not nearby") {
		t.Fatalf("error included unrelated source: %q", msg)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != content {
		t.Fatalf("after ambiguity: content = %q, err = %v", got, err)
	}

	r = (tool{}).Run(context.Background(), env, []byte(`{"path":"source.txt","edits":[{"oldText":"second\ncall()\nend second","newText":"second\nretry()\nend second"}]}`))
	if r.IsError || r.Change == nil {
		t.Fatalf("retry result = %+v", r)
	}
	got, err = os.ReadFile(path)
	if want := strings.Replace(content, "second\ncall()", "second\nretry()", 1); err != nil || string(got) != want {
		t.Fatalf("after retry: content = %q, err = %v; want %q", got, err, want)
	}
}

func TestEditChangeCarriesResolvedPath(t *testing.T) {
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
	r := (tool{}).Run(context.Background(), core.ToolEnv{Cwd: dir}, []byte(`{"path":"out","edits":[{"oldText":"old","newText":"new"}]}`))
	if r.IsError || r.Change == nil {
		t.Fatalf("result = %+v", r)
	}
	if r.Change.Path != link || r.Change.Written != resolved {
		t.Fatalf("change = %+v; want path %q written %q", r.Change, link, resolved)
	}
}
