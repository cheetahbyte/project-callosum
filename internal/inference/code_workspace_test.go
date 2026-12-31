package inference

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"

	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

// codeWorkspace is a small project with a file outside it that a symlink
// inside it points to.
func codeWorkspace(t *testing.T) string {
	t.Helper()
	dir, outside := t.TempDir(), t.TempDir()
	files := map[string]string{
		"src/a.go":       "package src\n\n// TODO first\n// TODO second\nfunc A() {}\n",
		"src/b.go":       "package src\n\n// TODO third\nfunc B() {}\n",
		"src/c.go":       "package src\n\nfunc C() {}\n",
		"docs/notes.txt": strings.Repeat("filler line that the model never needs to see\n", 200) + "ANSWER=42\n",
	}
	for name, content := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte(resultSentinel), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	return dir
}

const workspaceScript = `
counts = {}
for m in tools.grep("TODO", glob="*.go")["matches"]:
    counts[m["path"]] = counts.get(m["path"], 0) + 1
print("todos", sorted(counts.items()))
print("go files", len(tools.find("*.go")["matches"]))
for l in tools.read("docs/notes.txt")["content"].splitlines():
    if l.startswith("ANSWER="):
        print(l)
print("dirs", [e["name"] for e in tools.list(".")["entries"] if e["type"] == "dir"])
for p in ["link.txt", "../secret.txt", "missing.txt"]:
    print(p, "error" in tools.read(p))
`

// The shared runtime runs Code Mode against a real workspace, without the
// CLI: one code call replaces seven ordinary calls and their results.
func TestCodeRunsAgainstARealWorkspace(t *testing.T) {
	ws, err := localtools.OpenNative(codeWorkspace(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	f := newFixture(t, scripted(
		toolReply("", codeCall("call-1", workspaceScript)),
		reply("Done.", soma.StopEnd, nil),
	))
	rec := &recorder{}
	ctx, _ := deadlineCtx(t, 10*time.Second)
	res, err := RunEphemeral(ctx, f.config(), "count the todos", rec.observe, Tools{Call: ws.Call})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted || res.ToolCalls != 1 || res.NestedCalls != 7 {
		t.Fatalf("result = %+v", res)
	}
	m := sentResult(t, f, 1, "call-1")
	want := []string{
		`todos [("src/a.go", 2), ("src/b.go", 1)]`,
		"go files 3",
		"ANSWER=42",
		`dirs ["docs", "src"]`,
		"link.txt True", "../secret.txt True", "missing.txt True",
		"",
	}
	if got := strings.Split(m.Text(), "\n"); m.IsError || !slices.Equal(got, want) {
		t.Fatalf("code result = %q", m.Text())
	}
	var outcomes []ToolOutcome
	for _, ti := range finishedTools(rec) {
		outcomes = append(outcomes, ti.Outcome)
	}
	// The symlink out of the workspace fails in the workspace, the lexical
	// escape is rejected before it, and the missing file is an ordinary error.
	if !slices.Equal(outcomes, []ToolOutcome{ToolOK, ToolOK, ToolOK, ToolOK, ToolError, ToolRejected, ToolError, ToolOK}) {
		t.Fatalf("outcomes = %v", outcomes)
	}
	assertNoLeak(t, rec, res)
}

func TestCodeWorkspaceEffects(t *testing.T) {
	dir := codeWorkspace(t)
	ws, err := localtools.OpenNative(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	f := newFixture(t, scripted(
		toolReply("", codeCall("call-1", `tools.write("new.txt", "x")
r = tools.read({"path":"new.txt"})
tools.edit("new.txt", "x", "y", r["revision"])
print("error" in tools.edit("new.txt", "y", "z", r["revision"]))
print(tools.shell("cat new.txt")["stdout"])`), codeCall("call-2", `print(write("new.txt", "x"))`)),
		reply("Done.", soma.StopEnd, nil),
	))
	ctx, _ := deadlineCtx(t, 10*time.Second)
	res, err := RunEphemeral(ctx, f.config(), "write it", nil, Tools{Call: ws.Call})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted || res.NestedCalls != 5 {
		t.Fatalf("result = %+v", res)
	}
	if m := sentResult(t, f, 1, "call-1"); m.IsError || m.Text() != "True\ny\n" {
		t.Fatalf("script: %s", m.Text())
	}
	if m := sentResult(t, f, 1, "call-2"); !m.IsError {
		t.Fatal("bare write succeeded")
	}
	if b, err := fs.ReadFile(os.DirFS(dir), "new.txt"); err != nil || string(b) != "y" {
		t.Fatalf("file: %q, %v", b, err)
	}
}
