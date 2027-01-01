package check

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func fenceRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	top := t.TempDir()
	t.Setenv("AXON_HOME", filepath.Join(top, "home"))
	if out, err := exec.Command("git", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	for rel, src := range files {
		p := filepath.Join(top, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	resolved, err := filepath.EvalSymlinks(top)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func TestPromptReference(t *testing.T) {
	top := fenceRepo(t, map[string]string{
		"docs/plans/p.md": "# P\n",
		"docs/plans/q.md": "# Q\n",
		"notes/p.md":      "# N\n",
	})
	plan := filepath.Join(top, "docs", "plans", "p.md")
	tests := []struct {
		name, prompt string
		task         int
		ok           bool
	}{
		{"word with period", "Implement Task 3 of docs/plans/p.md.", 3, true},
		{"code span lower case", "Read `docs/plans/p.md`, task 3 only.", 3, true},
		{"two tasks", "Task 3 then Task 4 of docs/plans/p.md", 0, false},
		{"same task twice", "Task 3 of docs/plans/p.md; Task 3 is small.", 3, true},
		{"absolute", "Do Task 2 in " + plan + ")", 2, true},
		{"outside plans", "notes/p.md Task 1", 0, false},
		{"two plans", "Task 1 of docs/plans/p.md and docs/plans/q.md", 0, false},
		{"same plan twice", "Task 1 of docs/plans/p.md and `" + plan + "`", 1, true},
		{"no task", "Read docs/plans/p.md", 0, false},
		{"tasks word", "Tasks 3 of docs/plans/p.md", 0, false},
		{"missing plan", "Task 1 of docs/plans/none.md", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, task, ok := PromptReference(tt.prompt, top)
			if ok != tt.ok || task != tt.task || (ok && got != plan) {
				t.Fatalf("PromptReference = %q, %d, %v; want %q, %d, %v", got, task, ok, plan, tt.task, tt.ok)
			}
		})
	}
}

func TestLoadFence(t *testing.T) {
	src := "# Plan\n\n```\n### Task 3: fenced\n**Files:** `fenced.go`\n```\n\n" +
		"### Task 30: thirty\n\n**Files:** `thirty.go`\n\n" +
		"### Task 3: three\n\n**Files:** modify `a.go`, `internal/x.go:10-20`, `pkg/`; create `b.go:7`.\n\n- [ ] step `**Files:** c.go`\n\n" +
		"### Task 4\n\n- [ ] no files\n\n" +
		"### Task 5 five\n\n**Files:** `five.go`\n"
	top := fenceRepo(t, map[string]string{"docs/plans/p.md": src})
	plan := filepath.Join(top, "docs", "plans", "p.md")

	f, ok := LoadFence(plan, 3)
	if !ok {
		t.Fatal("LoadFence(3) not ok")
	}
	want := []string{top + "/a.go", top + "/internal/x.go", top + "/pkg/", top + "/b.go"}
	if !reflect.DeepEqual(f.Paths, want) || f.Repo != top || f.Task != 3 || f.Plan != plan {
		t.Fatalf("LoadFence(3) = %+v; want paths %v", f, want)
	}
	if f, ok := LoadFence(plan, 30); !ok || !reflect.DeepEqual(f.Paths, []string{top + "/thirty.go"}) {
		t.Fatalf("LoadFence(30) = %+v, %v", f, ok)
	}
	if f, ok := LoadFence(plan, 5); !ok || !reflect.DeepEqual(f.Paths, []string{top + "/five.go"}) {
		t.Fatalf("LoadFence(5) = %+v, %v", f, ok)
	}
	if _, ok := LoadFence(plan, 4); ok {
		t.Fatal("LoadFence(4) without a Files line is ok")
	}
	if _, ok := LoadFence(plan, 7); ok {
		t.Fatal("LoadFence(7) of a missing task is ok")
	}
}

func TestFenceMatch(t *testing.T) {
	src := "### Task 1: one\n\n**Files:** `internal/core/*.go`, `cmd/`, `docs/**/x.md`, `a.go`, `alias/*.go`\n"
	top := fenceRepo(t, map[string]string{"docs/plans/p.md": src, "real/keep": ""})
	if err := os.Symlink("real", filepath.Join(top, "alias")); err != nil {
		t.Fatal(err)
	}
	f, ok := LoadFence(filepath.Join(top, "docs", "plans", "p.md"), 1)
	if !ok {
		t.Fatal("LoadFence not ok")
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(top, link); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		path string
		in   bool
	}{
		{"internal/core/event.go", true},
		{"internal/core/sub/x.go", false},
		{"internal/core/event_test.txt", false},
		{"cmd/axon/a.go", true},
		{"cmd", true},
		{"cmdx/a.go", false},
		{"docs/x.md", true},
		{"docs/a/b/x.md", true},
		{"docs/a/b/y.md", false},
		{"docs/plans/other.md", true},
		{"a.go", true},
		{"README.md", false},
		{"alias/a.go", true},
		{"real/a.go", true},
		{"alias/sub/a.go", false},
	}
	for _, tt := range tests {
		if got := f.Contains(filepath.Join(top, tt.path)); got != tt.in {
			t.Errorf("Contains(%s) = %v; want %v", tt.path, got, tt.in)
		}
		if got := f.Contains(filepath.Join(link, tt.path)); got != tt.in {
			t.Errorf("Contains through a link (%s) = %v; want %v", tt.path, got, tt.in)
		}
	}
}

func TestReadOnlyCommand(t *testing.T) {
	tests := []struct {
		cmd string
		ok  bool
	}{
		{"rg x", true},
		{"git diff | head", true},
		{"FOO=1 rg x", true},
		{"git -C sub log --oneline", true},
		{"rg x 2>&1 | wc -l", true},
		{"rg 'a|b' src; ls", true},
		{"git commit -m x", false},
		{"rg x && go test ./...", false},
		{"ls; rm x", false},
		{"echo 'a|b'", false},
		{"rg x & rm y", false},
		{"rg x\nrm y", false},
		{"cat $(rm x)", false},
		{"cat `rm x`", false},
		{"rg 'unterminated", false},
		{"rg x 2>/dev/null", true},
		{"rg x > /dev/null 2>&1", true},
		{"rg x >&2", true},
		{"rg x 2>&1|head", true},
		{"rg x > out.txt", false},
		{"cat a >> b", false},
		{"git diff > p.patch", false},
		{"rg x >| out", false},
		{"rg x &> out", false},
		{"rg x 2>err.txt", false},
		{"rg x >out", false},
		{"rg x >&out", false},
		{"rg x > /dev/null.txt", false},
		{"rg x >", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := ReadOnlyCommand(tt.cmd); got != tt.ok {
			t.Errorf("ReadOnlyCommand(%q) = %v; want %v", tt.cmd, got, tt.ok)
		}
	}
	calls := []struct {
		name string
		args string
		ok   bool
	}{
		{"read", `{"path":"a"}`, true},
		{"multi_grep", `{}`, true},
		{"bash", `{"command":"rg x"}`, true},
		{"bash", `{"command":"rg x && go test ./..."}`, false},
		{"bash", `{}`, false},
		{"edit", `{}`, false},
		{"codemode", `{}`, false},
	}
	for _, c := range calls {
		if got := IsReadCall(c.name, json.RawMessage(c.args)); got != c.ok {
			t.Errorf("IsReadCall(%q, %s) = %v; want %v", c.name, c.args, got, c.ok)
		}
	}
}
