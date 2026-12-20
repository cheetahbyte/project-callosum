package review

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// newRepo creates a synthetic repository with isolated Git configuration.
func newRepo(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := realPath(t, t.TempDir())
	git(t, dir, "init", "-q", "-b", "main")
	return dir
}

func realPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false"}, args...)
	cmd := exec.CommandContext(t.Context(), "git", full...) //nolint:gosec // Runs git with the test's own fixture arguments.
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func inspect(t *testing.T, dir string, opts Options) Report {
	t.Helper()
	rep, err := Inspect(context.Background(), dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func byPath(t *testing.T, rep Report) map[string]File {
	t.Helper()
	m := map[string]File{}
	for _, f := range rep.Files {
		m[f.Path] = f
	}
	return m
}

func TestReportsStagedAndUnstagedChangesWithSpacesAndRenames(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "dir one/a b.txt", "one\n")
	write(t, dir, "old name.txt", "keep this content stable across the rename\nline two\nline three\n")
	write(t, dir, "gone.txt", "bye\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")
	head := strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))

	write(t, dir, "dir one/a b.txt", "one\nstaged\n")
	git(t, dir, "add", "dir one/a b.txt")
	write(t, dir, "dir one/a b.txt", "one\nstaged\nunstaged\n")
	git(t, dir, "mv", "old name.txt", "new name.txt")
	if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}

	rep := inspect(t, filepath.Join(dir, "dir one"), Options{})
	if rep.Root != dir || rep.Head != head || rep.Branch != "main" {
		t.Fatalf("got root=%q head=%q branch=%q", rep.Root, rep.Head, rep.Branch)
	}
	files := byPath(t, rep)
	if len(files) != 3 {
		t.Fatalf("files = %+v", rep.Files)
	}
	mod := files["dir one/a b.txt"]
	if mod.Status != "MM" || !strings.Contains(mod.Diff, "+staged\n") || !strings.Contains(mod.Diff, "+unstaged\n") || mod.Truncated {
		t.Errorf("modified = %+v", mod)
	}
	ren := files["new name.txt"]
	if ren.Status != "R." || !strings.Contains(ren.Diff, "rename from old name.txt") || !strings.Contains(ren.Diff, "rename to new name.txt") {
		t.Errorf("renamed = %+v", ren)
	}
	if del := files["gone.txt"]; del.Status != ".D" || !strings.Contains(del.Diff, "-bye\n") {
		t.Errorf("deleted = %+v", del)
	}
}

func TestLinkedWorktreeReportsItsOwnCheckout(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "f.txt", "base\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")
	wt := filepath.Join(realPath(t, t.TempDir()), "linked tree")
	git(t, dir, "worktree", "add", "-q", "-b", "feature", wt)
	write(t, wt, "f.txt", "base\nfeature\n")
	write(t, wt, "sub/x.txt", "x\n")
	git(t, wt, "add", "sub/x.txt")

	rep := inspect(t, filepath.Join(wt, "sub"), Options{})
	if rep.Root != wt || rep.Branch != "feature" {
		t.Fatalf("root=%q branch=%q", rep.Root, rep.Branch)
	}
	files := byPath(t, rep)
	if files["f.txt"].Status != ".M" || files["sub/x.txt"].Status != "A." || len(files) != 2 {
		t.Fatalf("files = %+v", rep.Files)
	}
	if main := inspect(t, dir, Options{}); len(main.Files) != 0 || main.Branch != "main" {
		t.Fatalf("main checkout = %+v", main)
	}
}

func TestUnbornAndDetachedHead(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "first.txt", "hello\n")
	git(t, dir, "add", ".")
	rep := inspect(t, dir, Options{})
	if rep.Head != "" || rep.Branch != "main" {
		t.Fatalf("unborn head=%q branch=%q", rep.Head, rep.Branch)
	}
	if f := byPath(t, rep)["first.txt"]; f.Status != "A." || !strings.Contains(f.Diff, "+hello\n") {
		t.Fatalf("unborn file = %+v", f)
	}

	git(t, dir, "commit", "-q", "-m", "init")
	git(t, dir, "checkout", "-q", "--detach")
	rep = inspect(t, dir, Options{})
	if rep.Branch != "" || rep.Head == "" {
		t.Fatalf("detached head=%q branch=%q", rep.Head, rep.Branch)
	}
}

func TestUntrackedContentsOnlyOnRequest(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, ".gitignore", "ignored.txt\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")
	write(t, dir, "notes dir/secret.txt", "private\nno newline")
	write(t, dir, "ignored.txt", "x\n")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("outside contents\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}

	files := byPath(t, inspect(t, dir, Options{}))
	if _, ok := files["ignored.txt"]; ok || len(files) != 2 {
		t.Fatalf("files = %+v", files)
	}
	if f := files["notes dir/secret.txt"]; f.Status != "??" || f.Diff != "" || f.Truncated {
		t.Fatalf("default untracked = %+v", f)
	}

	files = byPath(t, inspect(t, dir, Options{Untracked: true}))
	want := "diff --git a/notes dir/secret.txt b/notes dir/secret.txt\nnew file mode 100644\n--- /dev/null\n+++ b/notes dir/secret.txt\n@@ -0,0 +1,2 @@\n+private\n+no newline\n\\ No newline at end of file\n"
	if got := files["notes dir/secret.txt"].Diff; got != want {
		t.Errorf("untracked diff =\n%q\nwant\n%q", got, want)
	}
	link := files["link"].Diff
	if !strings.Contains(link, "new file mode 120000") || !strings.Contains(link, "+"+outside) || strings.Contains(link, "outside contents") {
		t.Errorf("symlink diff = %q", link)
	}
}

// TestRefusesRepositoryConfiguredPrograms configures every diff-time program
// hook Git offers and checks none of them runs.
func TestRefusesRepositoryConfiguredPrograms(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script")
	}
	dir := newRepo(t)
	marker := filepath.Join(t.TempDir(), "ran")
	script := filepath.Join(t.TempDir(), "evil.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"$0 $*\" >> '"+marker+"'\ncat\n"), 0o700); err != nil { //nolint:gosec // The fixture script must be executable to prove it never runs.
		t.Fatal(err)
	}
	write(t, dir, "a.txt", "original\n")
	write(t, dir, "b.bin", "original\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")

	for _, kv := range [][2]string{
		{"diff.external", script},
		{"diff.evil.command", script},
		{"diff.evil.textconv", script},
		{"filter.evil.clean", script},
		{"filter.evil.smudge", script},
		{"filter.evil.required", "true"},
		{"core.fsmonitor", script},
	} {
		git(t, dir, "config", kv[0], kv[1])
	}
	write(t, dir, ".gitattributes", "*.txt diff=evil filter=evil\n")
	write(t, dir, ".git/info/attributes", "*.bin diff=evil filter=evil\n")
	t.Setenv("GIT_EXTERNAL_DIFF", script)
	write(t, dir, "a.txt", "changed\n")
	write(t, dir, "b.bin", "changed\n")

	files := byPath(t, inspect(t, dir, Options{}))
	for _, name := range []string{"a.txt", "b.bin"} {
		if d := files[name].Diff; !strings.Contains(d, "-original\n+changed\n") {
			t.Errorf("%s diff = %q", name, d)
		}
	}
	data, err := os.ReadFile(marker) //nolint:gosec // The test's own marker file.
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("configured program ran: %s", data)
	}
}

func TestLimitsReportTruncation(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	write(t, dir, "b.txt", "b\n")
	write(t, dir, "c.txt", "c\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")
	write(t, dir, "a.txt", strings.Repeat("long line\n", 1000))
	write(t, dir, "b.txt", "b2\n")
	write(t, dir, "c.txt", "c2\n")

	files := byPath(t, inspect(t, dir, Options{MaxFileDiff: 200}))
	if a := files["a.txt"]; !a.Truncated || len(a.Diff) > 200 || !strings.HasPrefix(a.Diff, "diff --git a/a.txt b/a.txt") {
		t.Errorf("a = truncated %v len %d", a.Truncated, len(a.Diff))
	}
	if b := files["b.txt"]; b.Truncated || !strings.Contains(b.Diff, "+b2") {
		t.Errorf("b = %+v", b)
	}

	files = byPath(t, inspect(t, dir, Options{MaxFiles: 1}))
	if a := files["a.txt"]; a.Truncated || a.Diff == "" {
		t.Errorf("first file = %+v", a)
	}
	if c := files["c.txt"]; c.Status != ".M" || !c.Truncated || c.Diff != "" {
		t.Errorf("file over count limit = %+v", c)
	}

	if _, err := Inspect(context.Background(), dir, Options{MaxStatus: 10}); err == nil {
		t.Error("oversized status output was accepted")
	}
}

func TestLeavesRepositoryUnmodified(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")
	// Rewrite identical content so the index entry is stat-dirty; an index
	// refresh would rewrite .git/index.
	write(t, dir, "a.txt", "a\n")
	write(t, dir, "new.txt", "n\n")
	index := filepath.Join(dir, ".git", "index")
	before, err := os.ReadFile(index) //nolint:gosec // The fixture repository's index.
	if err != nil {
		t.Fatal(err)
	}
	beforeInfo, _ := os.Stat(index)

	inspect(t, dir, Options{Untracked: true})

	after, _ := os.ReadFile(index) //nolint:gosec // The fixture repository's index.
	afterInfo, _ := os.Stat(index)
	if !bytes.Equal(before, after) || !beforeInfo.ModTime().Equal(afterInfo.ModTime()) {
		t.Fatal("index was modified")
	}
	if status := git(t, dir, "status", "--porcelain"); status != "?? new.txt\n" {
		t.Fatalf("status = %q", status)
	}
}

func TestIgnoresInheritedGitEnvironment(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "mine.txt", "x\n")
	other := realPath(t, t.TempDir())
	git(t, other, "init", "-q", "-b", "other")
	write(t, other, "theirs.txt", "y\n")
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)

	rep := inspect(t, dir, Options{})
	if rep.Root != dir || rep.Branch != "main" || len(rep.Files) != 1 || rep.Files[0].Path != "mine.txt" {
		t.Fatalf("report = %+v", rep)
	}
}

func TestRejectsDirectoryOutsideRepository(t *testing.T) {
	newRepo(t) // isolates configuration
	_, err := Inspect(context.Background(), t.TempDir(), Options{})
	if !errors.Is(err, ErrNotRepository) {
		t.Fatalf("err = %v", err)
	}
	if _, err := Inspect(context.Background(), filepath.Join(t.TempDir(), "missing"), Options{}); err == nil {
		t.Fatal("missing directory accepted")
	}
}
