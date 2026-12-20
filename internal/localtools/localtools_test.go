package localtools_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

type entry struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Size *int64 `json:"size"`
}

type listResult struct {
	Path       string  `json:"path"`
	Offset     int64   `json:"offset"`
	Total      int64   `json:"total"`
	Entries    []entry `json:"entries"`
	NextOffset *int64  `json:"next_offset"`
}

type readResult struct {
	Path       string `json:"path"`
	Offset     int64  `json:"offset"`
	Size       int64  `json:"size"`
	Content    string `json:"content"`
	NextOffset *int64 `json:"next_offset"`
}

func open(t *testing.T, dir string) *localtools.Workspace {
	t.Helper()
	ws, err := localtools.Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	closeOnCleanup(t, ws)
	return ws
}

// closeOnCleanup closes ws when the test ends. A test may already have
// closed it; a second Close of a writable Workspace reports os.ErrClosed.
func closeOnCleanup(t *testing.T, ws *localtools.Workspace) {
	t.Helper()
	t.Cleanup(func() {
		if err := ws.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
			t.Errorf("Close: %v", err)
		}
	})
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func call(t *testing.T, ws *localtools.Workspace, name, args string) (string, error) {
	t.Helper()
	return ws.Call(context.Background(), name, json.RawMessage(args))
}

func mustList(t *testing.T, ws *localtools.Workspace, args string) listResult {
	t.Helper()
	out, err := call(t, ws, "list", args)
	if err != nil {
		t.Fatalf("list %s: %v", args, err)
	}
	var r listResult
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("list result is not JSON: %v: %q", err, out)
	}
	return r
}

func mustRead(t *testing.T, ws *localtools.Workspace, args string) readResult {
	t.Helper()
	out, err := call(t, ws, "read", args)
	if err != nil {
		t.Fatalf("read %s: %v", args, err)
	}
	var r readResult
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("read result is not JSON: %v: %q", err, out)
	}
	return r
}

func wantErr(t *testing.T, ws *localtools.Workspace, name, args, contains string, forbidden ...string) {
	t.Helper()
	out, err := call(t, ws, name, args)
	if err == nil {
		t.Fatalf("%s %s: want error, got result %q", name, args, out)
	}
	if out != "" {
		t.Errorf("%s %s: want empty result with error, got %q", name, args, out)
	}
	if !strings.Contains(err.Error(), contains) {
		t.Errorf("%s %s: error %q does not mention %q", name, args, err, contains)
	}
	for _, f := range forbidden {
		if f != "" && strings.Contains(err.Error(), f) {
			t.Errorf("%s %s: error %q leaks %q", name, args, err, f)
		}
	}
}

func TestOpenRejectsMissingOrNonDirectory(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "file"), "x")
	for _, p := range []string{filepath.Join(dir, "missing"), filepath.Join(dir, "file"), ""} {
		if ws, err := localtools.Open(p); err == nil {
			_ = ws.Close() // the test already fails
			t.Errorf("Open(%q): want error", p)
		}
	}
}

func TestListRootShowsSortedTypedEntries(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "b.txt"), "hello")
	write(t, filepath.Join(dir, "a", "inner.txt"), "x")
	if err := os.Symlink("b.txt", filepath.Join(dir, "c")); err != nil {
		t.Fatal(err)
	}
	ws := open(t, dir)

	r := mustList(t, ws, `{"path":"."}`)
	if r.Path != "." || r.Offset != 0 || r.Total != 3 || r.NextOffset != nil {
		t.Fatalf("unexpected page metadata: %+v", r)
	}
	got := []string{}
	for _, e := range r.Entries {
		got = append(got, e.Name+":"+e.Type)
	}
	if want := "a:dir b.txt:file c:symlink"; strings.Join(got, " ") != want {
		t.Fatalf("entries = %v, want %s", got, want)
	}
	if r.Entries[1].Size == nil || *r.Entries[1].Size != 5 {
		t.Errorf("file size = %v, want 5", r.Entries[1].Size)
	}
	if r.Entries[0].Size != nil {
		t.Errorf("directory has size %v, want none", *r.Entries[0].Size)
	}
}

func TestListResolvesRelativePathsInsideWorkspace(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "sub", "deep", "f.go"), "package f")
	ws := open(t, dir)
	for _, p := range []string{"sub/deep", "sub/../sub/deep", "./sub/deep/"} {
		r := mustList(t, ws, fmt.Sprintf(`{"path":%q}`, p))
		if len(r.Entries) != 1 || r.Entries[0].Name != "f.go" {
			t.Errorf("list %q = %+v", p, r.Entries)
		}
	}
}

func TestListPagesLargeDirectories(t *testing.T) {
	dir := t.TempDir()
	const n = 250
	for i := range n {
		write(t, filepath.Join(dir, fmt.Sprintf("f%03d", i)), "")
	}
	ws := open(t, dir)

	var names []string
	offset := int64(0)
	for pages := 0; ; pages++ {
		if pages > n {
			t.Fatal("paging does not terminate")
		}
		r := mustList(t, ws, fmt.Sprintf(`{"path":".","offset":%d}`, offset))
		if r.Total != n || r.Offset != offset {
			t.Fatalf("page metadata %+v", r)
		}
		if len(r.Entries) == 0 || len(r.Entries) > localtools.ListPageEntries {
			t.Fatalf("page has %d entries", len(r.Entries))
		}
		for _, e := range r.Entries {
			names = append(names, e.Name)
		}
		if r.NextOffset == nil {
			break
		}
		if *r.NextOffset != offset+int64(len(r.Entries)) {
			t.Fatalf("next_offset %d after %d entries from %d", *r.NextOffset, len(r.Entries), offset)
		}
		offset = *r.NextOffset
	}
	if len(names) != n {
		t.Fatalf("got %d names over all pages, want %d", len(names), n)
	}
	for i, name := range names {
		if name != fmt.Sprintf("f%03d", i) {
			t.Fatalf("names[%d] = %q: pages overlap or are unordered", i, name)
		}
	}

	end := mustList(t, ws, fmt.Sprintf(`{"path":".","offset":%d}`, n))
	if len(end.Entries) != 0 || end.NextOffset != nil {
		t.Errorf("offset at end: %+v", end)
	}
	wantErr(t, ws, "list", fmt.Sprintf(`{"path":".","offset":%d}`, n+1), "offset")
}

func TestReadReturnsUTF8Text(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "docs", "note.md"), "Grüße, 世界\n")
	ws := open(t, dir)

	r := mustRead(t, ws, `{"path":"docs/note.md"}`)
	if r.Content != "Grüße, 世界\n" || r.NextOffset != nil || r.Size != int64(len("Grüße, 世界\n")) {
		t.Fatalf("read = %+v", r)
	}
	r = mustRead(t, ws, `{"path":"docs/note.md","offset":8}`)
	if r.Content != " 世界\n" || r.Offset != 8 {
		t.Fatalf("read at offset = %+v", r)
	}
	empty := mustRead(t, ws, fmt.Sprintf(`{"path":"docs/note.md","offset":%d}`, len("Grüße, 世界\n")))
	if empty.Content != "" || empty.NextOffset != nil {
		t.Errorf("read at end = %+v", empty)
	}
	wantErr(t, ws, "read", `{"path":"docs/note.md","offset":1000}`, "offset")
}

func TestReadPagesWithoutSplittingCharacters(t *testing.T) {
	dir := t.TempDir()
	// 3-byte runes misaligned against the page size force boundary trimming.
	content := "a" + strings.Repeat("世", localtools.ReadPageBytes)
	write(t, filepath.Join(dir, "big.txt"), content)
	ws := open(t, dir)

	var b strings.Builder
	offset := int64(0)
	for pages := 0; ; pages++ {
		if pages > len(content) {
			t.Fatal("paging does not terminate")
		}
		r := mustRead(t, ws, fmt.Sprintf(`{"path":"big.txt","offset":%d}`, offset))
		if len(r.Content) == 0 || len(r.Content) > localtools.ReadPageBytes {
			t.Fatalf("page has %d bytes", len(r.Content))
		}
		if !utf8.ValidString(r.Content) {
			t.Fatal("page splits a character")
		}
		b.WriteString(r.Content)
		if r.NextOffset == nil {
			break
		}
		if *r.NextOffset != offset+int64(len(r.Content)) {
			t.Fatalf("next_offset %d after %d bytes from %d", *r.NextOffset, len(r.Content), offset)
		}
		offset = *r.NextOffset
	}
	if b.String() != content {
		t.Fatal("concatenated pages differ from file")
	}
}

func TestReadRejectsNonText(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "latin1.txt"), "caf\xe9")
	write(t, filepath.Join(dir, "nul.bin"), "ab\x00cd")
	write(t, filepath.Join(dir, "utf8.txt"), "é")
	ws := open(t, dir)
	wantErr(t, ws, "read", `{"path":"latin1.txt"}`, "UTF-8")
	wantErr(t, ws, "read", `{"path":"nul.bin"}`, "UTF-8")
	wantErr(t, ws, "read", `{"path":"utf8.txt","offset":1}`, "UTF-8")
}

func TestDeniesEscapesWithoutLeakingHostPaths(t *testing.T) {
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret.txt"), "SENTINEL-SECRET")
	dir := t.TempDir()
	write(t, filepath.Join(dir, "ok.txt"), "fine")
	if err := os.Symlink(outside, filepath.Join(dir, "outdir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(dir, "outfile")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../"+filepath.Base(outside), filepath.Join(dir, "relout")); err != nil {
		t.Fatal(err)
	}
	ws := open(t, dir)

	cases := []struct{ name, path string }{
		{"read", "../" + filepath.Base(outside) + "/secret.txt"},
		{"read", filepath.Join(outside, "secret.txt")},
		{"read", "outfile"},
		{"read", "outdir/secret.txt"},
		{"read", "relout/secret.txt"},
		{"list", ".."},
		{"list", outside},
		{"list", "outdir"},
		{"list", "relout"},
	}
	for _, c := range cases {
		wantErr(t, ws, c.name, fmt.Sprintf(`{"path":%q}`, c.path), "outside the workspace", dir, outside, "SENTINEL-SECRET")
	}
	// The workspace remains usable after denied calls.
	if r := mustRead(t, ws, `{"path":"ok.txt"}`); r.Content != "fine" {
		t.Fatalf("read after denial = %+v", r)
	}
}

func TestFollowsSymlinksThatStayInside(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "real", "f.txt"), "inside")
	if err := os.Symlink("real", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	ws := open(t, dir)
	if r := mustRead(t, ws, `{"path":"link/f.txt"}`); r.Content != "inside" {
		t.Fatalf("read via link = %+v", r)
	}
	if r := mustList(t, ws, `{"path":"link"}`); len(r.Entries) != 1 {
		t.Fatalf("list via link = %+v", r)
	}
}

func TestReportsWrongKindsAndMissingPaths(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "f.txt"), "x")
	ws := open(t, dir)
	wantErr(t, ws, "read", `{"path":"."}`, "not a regular file")
	wantErr(t, ws, "list", `{"path":"f.txt"}`, "not a directory")
	wantErr(t, ws, "read", `{"path":"nope.txt"}`, "not found", dir)
	wantErr(t, ws, "list", `{"path":"nope"}`, "not found", dir)
	wantErr(t, ws, "read", `{"path":"f.txt/x"}`, "", dir)
}

func TestRejectsMalformedCalls(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "f.txt"), "x")
	ws := open(t, dir)

	wantErr(t, ws, "write", `{"path":"f.txt"}`, "unknown tool")
	wantErr(t, ws, "", `{"path":"f.txt"}`, "unknown tool")
	for _, args := range []string{
		``,
		`null`,
		`not json`,
		`[]`,
		`{}`,
		`{"path":""}`,
		`{"path":5}`,
		`{"path":"f.txt","offset":-1}`,
		`{"path":"f.txt","offset":1.5}`,
		`{"path":"f.txt","offset":"0"}`,
		`{"path":"f.txt","extra":true}`,
		`{"path":"f.txt"} {"path":"f.txt"}`,
		`{"path":"f\u0000.txt"}`,
	} {
		for _, name := range []string{"list", "read"} {
			wantErr(t, ws, name, args, "invalid arguments")
		}
	}
}

func TestStopsWhenCancelledOrClosed(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "f.txt"), "x")
	ws, err := localtools.Open(dir)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if out, err := ws.Call(ctx, "read", json.RawMessage(`{"path":"f.txt"}`)); err == nil {
		t.Errorf("cancelled call returned %q", out)
	}

	if err := ws.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if out, err := call(t, ws, "read", `{"path":"f.txt"}`); err == nil {
		t.Errorf("call after Close returned %q", out)
	} else if strings.Contains(err.Error(), dir) {
		t.Errorf("error leaks workspace path: %v", err)
	}
}

func TestConcurrentCalls(t *testing.T) {
	dir := t.TempDir()
	for i := range 20 {
		write(t, filepath.Join(dir, fmt.Sprintf("f%02d.txt", i)), fmt.Sprintf("file %d", i))
	}
	ws := open(t, dir)

	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			path := fmt.Sprintf("f%02d.txt", i)
			out, err := call(t, ws, "read", fmt.Sprintf(`{"path":%q}`, path))
			if err != nil || !strings.Contains(out, fmt.Sprintf("file %d", i)) {
				t.Errorf("read %s = %q, %v", path, out, err)
			}
			if _, err := call(t, ws, "list", `{"path":"."}`); err != nil {
				t.Errorf("list: %v", err)
			}
		})
	}
	wg.Wait()
}
