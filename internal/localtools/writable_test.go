package localtools_test

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

type mutation struct {
	Path     string `json:"path"`
	Revision string `json:"revision"`
}

type revRead struct {
	readResult
	Revision *string `json:"revision"`
}

func openW(t *testing.T, dir string) *localtools.Workspace {
	t.Helper()
	ws, err := localtools.OpenWritable(dir)
	if err != nil {
		t.Fatalf("OpenWritable: %v", err)
	}
	closeOnCleanup(t, ws)
	return ws
}

func revision(t *testing.T, ws *localtools.Workspace, path string) string {
	t.Helper()
	out, err := call(t, ws, "read", fmt.Sprintf(`{"path":%q}`, path))
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var r revRead
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("read result is not JSON: %v", err)
	}
	if r.Revision == nil || *r.Revision == "" {
		t.Fatalf("read %s has no revision: %s", path, out)
	}
	return *r.Revision
}

func mustMutate(t *testing.T, ws *localtools.Workspace, name string, args any) mutation {
	t.Helper()
	b, _ := json.Marshal(args)
	out, err := call(t, ws, name, string(b))
	if err != nil {
		t.Fatalf("%s %s: %v", name, b, err)
	}
	var m mutation
	dec := json.NewDecoder(strings.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("%s result is not JSON: %v: %q", name, err, out)
	}
	return m
}

func wantMutateErr(t *testing.T, ws *localtools.Workspace, name string, args any, contains string, forbidden ...string) {
	t.Helper()
	b, _ := json.Marshal(args)
	wantErr(t, ws, name, string(b), contains, forbidden...)
}

func fileContent(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // Path belongs to the test fixture.
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != dir {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

func wantNames(t *testing.T, dir string, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := names(t, dir); !slices.Equal(got, want) {
		t.Fatalf("workspace contains %v, want %v", got, want)
	}
}

type W = map[string]any

func TestOpenStaysReadOnly(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "f.txt"), "x")
	ws := open(t, dir)

	out, err := call(t, ws, "read", `{"path":"f.txt"}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "revision") {
		t.Errorf("read-only read exposes a revision: %s", out)
	}
	wantErr(t, ws, "write", `{"path":"new.txt","content":"y"}`, "unknown tool")
	wantErr(t, ws, "edit", `{"path":"f.txt","old":"x","new":"y","revision":"r"}`, "unknown tool")
	wantNames(t, dir, "f.txt")
}

func TestWriteCreatesOnlyAbsentFiles(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "sub", "keep.txt"), "original")
	ws := openW(t, dir)

	m := mustMutate(t, ws, "write", W{"path": "./sub/../sub/new.txt", "content": "héllo\n"})
	if m.Path != "sub/new.txt" || m.Revision == "" {
		t.Fatalf("create result = %+v", m)
	}
	if got := fileContent(t, filepath.Join(dir, "sub", "new.txt")); got != "héllo\n" {
		t.Fatalf("created content = %q", got)
	}
	if rev := revision(t, ws, "sub/new.txt"); rev != m.Revision {
		t.Errorf("read revision %q differs from create revision %q", rev, m.Revision)
	}
	empty := mustMutate(t, ws, "write", W{"path": "empty.txt", "content": ""})
	if empty.Path != "empty.txt" || fileContent(t, filepath.Join(dir, "empty.txt")) != "" {
		t.Errorf("empty create = %+v", empty)
	}

	wantMutateErr(t, ws, "write", W{"path": "sub/keep.txt", "content": "clobber"}, "already exists")
	wantMutateErr(t, ws, "write", W{"path": "sub", "content": "clobber"}, "already exists")
	if got := fileContent(t, filepath.Join(dir, "sub", "keep.txt")); got != "original" {
		t.Fatalf("exclusive create overwrote a file: %q", got)
	}
	wantMutateErr(t, ws, "write", W{"path": "missing/new.txt", "content": "x"}, "not found")
	wantNames(t, dir, "empty.txt", "sub", "sub/keep.txt", "sub/new.txt")
}

func TestWriteReplacesOnlyTheObservedRevision(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "f.txt"), "v1")
	ws := openW(t, dir)

	rev1 := revision(t, ws, "f.txt")
	m := mustMutate(t, ws, "write", W{"path": "f.txt", "content": "v2", "revision": rev1})
	if m.Path != "f.txt" || m.Revision == rev1 {
		t.Fatalf("replace result = %+v", m)
	}
	if got := fileContent(t, filepath.Join(dir, "f.txt")); got != "v2" {
		t.Fatalf("replaced content = %q", got)
	}

	wantMutateErr(t, ws, "write", W{"path": "f.txt", "content": "v3", "revision": rev1}, "read it again")
	mustMutate(t, ws, "write", W{"path": "f.txt", "content": "v3", "revision": m.Revision})

	rev3 := revision(t, ws, "f.txt")
	write(t, filepath.Join(dir, "f.txt"), "external")
	wantMutateErr(t, ws, "write", W{"path": "f.txt", "content": "v4", "revision": rev3}, "read it again")
	if got := fileContent(t, filepath.Join(dir, "f.txt")); got != "external" {
		t.Fatalf("stale replace changed the file: %q", got)
	}
	wantMutateErr(t, ws, "write", W{"path": "gone.txt", "content": "x", "revision": rev3}, "not found")
	wantNames(t, dir, "f.txt")
}

func TestRejectsRevisionsThisWorkspaceDidNotIssue(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a.txt"), "same")
	write(t, filepath.Join(dir, "b.txt"), "same")

	first := openW(t, dir)
	oldRev := revision(t, first, "a.txt")
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	ws := openW(t, dir)

	sum := sha256.Sum256([]byte("same"))
	for _, rev := range []string{
		oldRev,                     // issued by an earlier Workspace
		revision(t, ws, "b.txt"),   // issued for another path with equal content
		hex.EncodeToString(sum[:]), // derived from content alone
		"",
	} {
		wantMutateErr(t, ws, "write", W{"path": "a.txt", "content": "x", "revision": rev}, "")
		wantMutateErr(t, ws, "edit", W{"path": "a.txt", "old": "same", "new": "x", "revision": rev}, "")
	}
	if got := fileContent(t, filepath.Join(dir, "a.txt")); got != "same" {
		t.Fatalf("unobserved revision changed the file: %q", got)
	}
}

func TestEditReplacesOneExactUniqueMatch(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "f.go"), "func a() {}\nfunc b() {}\n")
	write(t, filepath.Join(dir, "rep.txt"), "x = 1\nx = 1\n")
	write(t, filepath.Join(dir, "ovl.txt"), "aaa")
	ws := openW(t, dir)

	rev := revision(t, ws, "f.go")
	m := mustMutate(t, ws, "edit", W{"path": "f.go", "old": "func b() {}", "new": "func b() { a() }", "revision": rev})
	if want := "func a() {}\nfunc b() { a() }\n"; fileContent(t, filepath.Join(dir, "f.go")) != want || m.Path != "f.go" {
		t.Fatalf("edit result %+v, content %q", m, fileContent(t, filepath.Join(dir, "f.go")))
	}
	wantMutateErr(t, ws, "edit", W{"path": "f.go", "old": "func a", "new": "func c", "revision": rev}, "read it again")
	wantMutateErr(t, ws, "edit", W{"path": "f.go", "old": "missing", "new": "x", "revision": m.Revision}, "not found in the file")

	repRev := revision(t, ws, "rep.txt")
	wantMutateErr(t, ws, "edit", W{"path": "rep.txt", "old": "x = 1", "new": "x = 2", "revision": repRev}, "more than once")
	ovlRev := revision(t, ws, "ovl.txt")
	wantMutateErr(t, ws, "edit", W{"path": "ovl.txt", "old": "aa", "new": "b", "revision": ovlRev}, "more than once")
	if fileContent(t, filepath.Join(dir, "rep.txt")) != "x = 1\nx = 1\n" || fileContent(t, filepath.Join(dir, "ovl.txt")) != "aaa" {
		t.Fatal("ambiguous edit changed a file")
	}

	mustMutate(t, ws, "edit", W{"path": "f.go", "old": " a() }", "new": "", "revision": m.Revision})
	if got := fileContent(t, filepath.Join(dir, "f.go")); got != "func a() {}\nfunc b() {\n" {
		t.Fatalf("deletion = %q", got)
	}
	wantNames(t, dir, "f.go", "ovl.txt", "rep.txt")
}

func TestMutationsPreserveFileMode(t *testing.T) {
	dir := t.TempDir()
	for name, mode := range map[string]os.FileMode{"private.txt": 0o600, "run.sh": 0o751} {
		p := filepath.Join(dir, name)
		write(t, p, "echo one\n")
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
	}
	ws := openW(t, dir)

	mustMutate(t, ws, "write", W{"path": "private.txt", "content": "secret\n", "revision": revision(t, ws, "private.txt")})
	mustMutate(t, ws, "edit", W{"path": "run.sh", "old": "one", "new": "two", "revision": revision(t, ws, "run.sh")})
	for name, want := range map[string]os.FileMode{"private.txt": 0o600, "run.sh": 0o751} {
		fi, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode() != want {
			t.Errorf("%s mode = %v, want %v", name, fi.Mode(), want)
		}
	}
}

func TestMutationsDenyUnsafePaths(t *testing.T) {
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret.txt"), "SENTINEL")
	dir := t.TempDir()
	write(t, filepath.Join(dir, "real.txt"), "inside")
	write(t, filepath.Join(dir, "d", "x.txt"), "x")
	for link, target := range map[string]string{
		"outdir":   outside,
		"outfile":  filepath.Join(outside, "secret.txt"),
		"inlink":   "real.txt",
		"dangling": "nowhere.txt",
	} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	ws := openW(t, dir)
	rev := revision(t, ws, "real.txt")

	for _, p := range []string{
		"../" + filepath.Base(outside) + "/new.txt",
		filepath.Join(outside, "new.txt"),
		"outdir/new.txt",
		"outdir/secret.txt",
		"outfile",
		"inlink",
		"dangling",
		".",
		"..",
		"d/..",
	} {
		wantMutateErr(t, ws, "write", W{"path": p, "content": "pwned"}, "", dir, outside)
		wantMutateErr(t, ws, "write", W{"path": p, "content": "pwned", "revision": rev}, "", dir, outside)
		wantMutateErr(t, ws, "edit", W{"path": p, "old": "inside", "new": "pwned", "revision": rev}, "", dir, outside)
	}
	wantMutateErr(t, ws, "write", W{"path": "inlink", "content": "x", "revision": rev}, "symlink")
	wantMutateErr(t, ws, "write", W{"path": "outdir/new.txt", "content": "x"}, "outside the workspace")

	if got := names(t, outside); !slices.Equal(got, []string{"secret.txt"}) || fileContent(t, filepath.Join(outside, "secret.txt")) != "SENTINEL" {
		t.Fatalf("outside directory changed: %v", got)
	}
	if fileContent(t, filepath.Join(dir, "real.txt")) != "inside" {
		t.Fatal("write through a symlink changed its target")
	}
	wantNames(t, dir, "d", "d/x.txt", "dangling", "inlink", "outdir", "outfile", "real.txt")
}

func TestMutationsAreBounded(t *testing.T) {
	dir := t.TempDir()
	big := strings.Repeat("a", localtools.MaxFileBytes+1)
	write(t, filepath.Join(dir, "big.txt"), big)
	write(t, filepath.Join(dir, "f.txt"), "seed")
	ws := openW(t, dir)

	out, err := call(t, ws, "read", `{"path":"big.txt"}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, `"revision"`) {
		t.Error("oversized file has a revision")
	}

	wantMutateErr(t, ws, "write", W{"path": "huge.txt", "content": big}, "larger than")
	rev := revision(t, ws, "f.txt")
	wantMutateErr(t, ws, "edit", W{"path": "f.txt", "old": "seed", "new": big, "revision": rev}, "larger than")
	wantMutateErr(t, ws, "write", W{"path": "bin.txt", "content": "a\x00b"}, "UTF-8")
	wantMutateErr(t, ws, "write", W{"path": "f.txt", "content": "a\x00b", "revision": rev}, "UTF-8")
	// Raw invalid UTF-8 would otherwise decode silently as U+FFFD.
	wantErr(t, ws, "write", "{\"path\":\"bad.txt\",\"content\":\"caf\xe9\"}", "invalid arguments")
	mustMutate(t, ws, "write", W{"path": "max.txt", "content": big[1:]})
	if fileContent(t, filepath.Join(dir, "f.txt")) != "seed" {
		t.Fatal("rejected mutation changed the file")
	}
	wantNames(t, dir, "big.txt", "f.txt", "max.txt")
}

func TestRejectsMalformedMutations(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "f.txt"), "x")
	ws := openW(t, dir)
	rev := revision(t, ws, "f.txt")

	for _, args := range []string{
		``, `null`, `[]`, `{}`,
		`{"path":"n.txt"}`,
		`{"content":"x"}`,
		`{"path":"n.txt","content":5}`,
		`{"path":"n.txt","content":"x","revision":5}`,
		`{"path":"n.txt","content":"x","extra":1}`,
		`{"path":"n.txt","content":"x"} {}`,
		`{"path":"n.txt","content":"x","offset":0}`,
	} {
		wantErr(t, ws, "write", args, "invalid arguments")
	}
	for _, args := range []string{
		`{"path":"f.txt","old":"x","new":"y"}`,
		fmt.Sprintf(`{"path":"f.txt","old":"","new":"y","revision":%q}`, rev),
		fmt.Sprintf(`{"path":"f.txt","old":"x","revision":%q}`, rev),
		fmt.Sprintf(`{"path":"f.txt","new":"y","revision":%q}`, rev),
		fmt.Sprintf(`{"path":"f.txt","old":"x","new":"x","revision":%q}`, rev),
		fmt.Sprintf(`{"path":"f.txt","old":"x","new":"y","revision":%q,"content":"z"}`, rev),
	} {
		wantErr(t, ws, "edit", args, "invalid arguments")
	}
	wantErr(t, ws, "read", `{"path":"f.txt","revision":"r"}`, "invalid arguments")
	wantErr(t, ws, "delete", `{"path":"f.txt"}`, "unknown tool")
	if fileContent(t, filepath.Join(dir, "f.txt")) != "x" {
		t.Fatal("malformed call changed the file")
	}
	wantNames(t, dir, "f.txt")
}

func TestFailedReplacementLeavesFileAndNoTemporaryFiles(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	write(t, filepath.Join(dir, "locked", "f.txt"), "original")
	ws := openW(t, dir)
	rev := revision(t, ws, "locked/f.txt")

	locked := filepath.Join(dir, "locked")
	if err := os.Chmod(locked, 0o500); err != nil { //nolint:gosec // Temporary directory needs owner traversal for the permissions test.
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(locked, 0o700); err != nil { //nolint:gosec // Temporary directory needs owner traversal for the permissions test.
			t.Error(err)
		}
	})

	wantMutateErr(t, ws, "write", W{"path": "locked/f.txt", "content": "new", "revision": rev}, "permission denied", dir)
	wantMutateErr(t, ws, "edit", W{"path": "locked/f.txt", "old": "original", "new": "new", "revision": rev}, "permission denied", dir)
	wantMutateErr(t, ws, "write", W{"path": "locked/g.txt", "content": "new"}, "permission denied", dir)
	if err := os.Chmod(locked, 0o700); err != nil { //nolint:gosec // Temporary directory needs owner traversal for the permissions test.
		t.Fatal(err)
	}
	if fileContent(t, filepath.Join(locked, "f.txt")) != "original" {
		t.Fatal("failed replacement changed the file")
	}
	wantNames(t, dir, "locked", "locked/f.txt")
	mustMutate(t, ws, "write", W{"path": "locked/f.txt", "content": "new", "revision": rev})
	wantNames(t, dir, "locked", "locked/f.txt")
}

func TestCancelledMutationsHaveNoEffect(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "f.txt"), "x")
	ws := openW(t, dir)
	rev := revision(t, ws, "f.txt")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for name, args := range map[string]string{
		"write": `{"path":"new.txt","content":"y"}`,
		"edit":  fmt.Sprintf(`{"path":"f.txt","old":"x","new":"y","revision":%q}`, rev),
	} {
		if out, err := ws.Call(ctx, name, json.RawMessage(args)); err == nil || !strings.Contains(err.Error(), "cancelled") {
			t.Errorf("cancelled %s = %q, %v", name, out, err)
		}
	}
	if fileContent(t, filepath.Join(dir, "f.txt")) != "x" {
		t.Fatal("cancelled edit changed the file")
	}
	wantNames(t, dir, "f.txt")
}

func TestClosedWritableWorkspaceRejectsMutations(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "f.txt"), "x")
	ws, err := localtools.OpenWritable(dir)
	if err != nil {
		t.Fatal(err)
	}
	rev := revision(t, ws, "f.txt")
	if err := ws.Close(); err != nil {
		t.Fatal(err)
	}
	wantMutateErr(t, ws, "write", W{"path": "f.txt", "content": "y", "revision": rev}, "closed", dir)
	wantMutateErr(t, ws, "write", W{"path": "n.txt", "content": "y"}, "closed", dir)
	wantNames(t, dir, "f.txt")
}

func TestConcurrentMutationsDoNotOverlap(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "f.txt"), "base")
	ws := openW(t, dir)
	rev := revision(t, ws, "f.txt")

	const n = 16
	var wg sync.WaitGroup
	var mu sync.Mutex
	var edits, creates []string
	for i := range n {
		wg.Go(func() {
			content := fmt.Sprintf("writer %d", i)
			b, _ := json.Marshal(W{"path": "f.txt", "content": content, "revision": rev})
			if _, err := ws.Call(context.Background(), "write", b); err == nil {
				mu.Lock()
				edits = append(edits, content)
				mu.Unlock()
			} else if !strings.Contains(err.Error(), "read it again") {
				t.Errorf("losing replace: %v", err)
			}
			b, _ = json.Marshal(W{"path": "new.txt", "content": content})
			if _, err := ws.Call(context.Background(), "write", b); err == nil {
				mu.Lock()
				creates = append(creates, content)
				mu.Unlock()
			} else if !strings.Contains(err.Error(), "already exists") {
				t.Errorf("losing create: %v", err)
			}
		})
	}
	wg.Wait()
	if len(edits) != 1 || fileContent(t, filepath.Join(dir, "f.txt")) != edits[0] {
		t.Fatalf("%d replacements of one revision succeeded: %v", len(edits), edits)
	}
	if len(creates) != 1 || fileContent(t, filepath.Join(dir, "new.txt")) != creates[0] {
		t.Fatalf("%d exclusive creates succeeded: %v", len(creates), creates)
	}
	wantNames(t, dir, "f.txt", "new.txt")
}

func TestWritableWorkspacesShareADirectoryUnlessOneIsExclusive(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "f.txt"), "x")
	first, err := localtools.OpenWritable(dir)
	if err != nil {
		t.Fatal(err)
	}
	second, err := localtools.OpenWritable(dir)
	if err != nil {
		t.Fatal(err)
	}
	rev, stale := revision(t, second, "f.txt"), revision(t, first, "f.txt")
	if _, err = call(t, second, "write", fmt.Sprintf(`{"path":"f.txt","content":"second","revision":%q}`, rev)); err != nil {
		t.Fatal(err)
	}
	if _, err = call(t, first, "write", fmt.Sprintf(`{"path":"f.txt","content":"first","revision":%q}`, stale)); err == nil {
		t.Fatal("a stale revision overwrote another workspace's edit")
	}
	if _, err = localtools.OpenExclusive(dir); !errors.Is(err, localtools.ErrBusy) || strings.Contains(err.Error(), dir) {
		t.Fatalf("OpenExclusive beside writers = %v", err)
	}
	if err = errors.Join(first.Close(), second.Close()); err != nil {
		t.Fatal(err)
	}
	only, err := localtools.OpenExclusive(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = localtools.OpenWritable(dir); !errors.Is(err, localtools.ErrBusy) {
		t.Fatalf("OpenWritable beside an exclusive holder = %v", err)
	}
	if err = only.Close(); err != nil {
		t.Fatal(err)
	}
	openW(t, dir)
}

func TestWorkspacesRacingForOneRevisionKeepOneEdit(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "f.txt"), "x")
	var wg sync.WaitGroup
	var won atomic.Int32
	start := make(chan struct{})
	for i := range 16 {
		ws := openW(t, dir)
		args := fmt.Sprintf(`{"path":"f.txt","content":"writer %d","revision":%q}`, i, revision(t, ws, "f.txt"))
		wg.Go(func() {
			<-start
			if _, err := ws.Call(t.Context(), "write", json.RawMessage(args)); err == nil {
				won.Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	if won.Load() != 1 {
		t.Fatalf("%d edits of one revision succeeded", won.Load())
	}
}

// TestHelperHoldWriter is run as a subprocess by TestWriterSlotSpansProcesses.
func TestHelperHoldWriter(t *testing.T) {
	dir := os.Getenv("LOCALTOOLS_HOLD_WRITER")
	if dir == "" {
		t.Skip("helper process only")
	}
	ws, err := localtools.OpenWritable(dir)
	if err != nil {
		fmt.Println("error:", err)
		return
	}
	defer func() {
		if err := ws.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()
	fmt.Println("ready")
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		t.Errorf("read stdin: %v", err)
	}
}

func TestWriterSlotSpansProcesses(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestHelperHoldWriter$") //nolint:gosec // Re-executes this test binary with fixture arguments only.
	cmd.Env = append(os.Environ(), "LOCALTOOLS_HOLD_WRITER="+dir)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(stdout).ReadString('\n')
	if strings.TrimSpace(line) != "ready" {
		_ = stdin.Close()
		_ = cmd.Wait()
		t.Fatalf("helper did not acquire the writer slot: %q", line)
	}
	if ws, err := localtools.OpenExclusive(dir); err == nil {
		_ = ws.Close()
		t.Error("exclusive workspace opened while another process writes")
	}
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("helper: %v", err)
	}
	openW(t, dir)
}
