package localtools_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

type findResult struct {
	Path    string `json:"path"`
	Pattern string `json:"pattern"`
	Offset  int64  `json:"offset"`
	Matches []struct {
		Path string `json:"path"`
		Type string `json:"type"`
	} `json:"matches"`
	NextOffset *int64 `json:"next_offset"`
	Incomplete string `json:"incomplete"`
}

type grepMatch struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

type grepResult struct {
	Path         string      `json:"path"`
	Pattern      string      `json:"pattern"`
	Offset       int64       `json:"offset"`
	Matches      []grepMatch `json:"matches"`
	FilesScanned int         `json:"files_scanned"`
	FilesSkipped int         `json:"files_skipped"`
	NextOffset   *int64      `json:"next_offset"`
	Incomplete   string      `json:"incomplete"`
}

func mustFind(t *testing.T, ws *localtools.Workspace, args string) findResult {
	t.Helper()
	out, err := call(t, ws, "find", args)
	if err != nil {
		t.Fatalf("find %s: %v", args, err)
	}
	var r findResult
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("find result is not JSON: %v: %q", err, out)
	}
	return r
}

func mustGrep(t *testing.T, ws *localtools.Workspace, args string) grepResult {
	t.Helper()
	out, err := call(t, ws, "grep", args)
	if err != nil {
		t.Fatalf("grep %s: %v", args, err)
	}
	var r grepResult
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("grep result is not JSON: %v: %q", err, out)
	}
	return r
}

func foundPaths(r findResult) []string {
	var out []string
	for _, m := range r.Matches {
		out = append(out, m.Path+":"+m.Type)
	}
	return out
}

func grepLines(r grepResult) []string {
	var out []string
	for _, m := range r.Matches {
		out = append(out, fmt.Sprintf("%s:%d:%s", m.Path, m.Line, m.Text))
	}
	return out
}

// searchTree builds a small project with ignored directories, an escaping
// symlink and an internal one.
func searchTree(t *testing.T) (dir, outside string) {
	t.Helper()
	outside = t.TempDir()
	write(t, filepath.Join(outside, "leak.go"), "package leak // SENTINEL-SECRET\n")
	dir = t.TempDir()
	write(t, filepath.Join(dir, "main.go"), "package main\n\nfunc main() { run() }\n")
	write(t, filepath.Join(dir, "internal", "run", "run.go"), "package run\n\n// Run starts the work.\nfunc Run() {}\n")
	write(t, filepath.Join(dir, "internal", "run", "run_test.go"), "package run\n\nfunc TestRun() { Run() }\n")
	write(t, filepath.Join(dir, "README.md"), "# Run\nhow to run\n")
	write(t, filepath.Join(dir, ".git", "config.go"), "package git // func Run\n")
	write(t, filepath.Join(dir, "node_modules", "dep", "index.go"), "package dep // func Run\n")
	if err := os.Symlink(outside, filepath.Join(dir, "outdir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "leak.go"), filepath.Join(dir, "outfile.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("internal", filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	return dir, outside
}

func TestFindMatchesNamesRecursivelyWithoutIgnoredDirsOrSymlinks(t *testing.T) {
	dir, _ := searchTree(t)
	ws := open(t, dir)

	r := mustFind(t, ws, `{"pattern":"*.go"}`)
	want := []string{"internal/run/run.go:file", "internal/run/run_test.go:file", "main.go:file", "outfile.go:symlink"}
	if got := foundPaths(r); !slices.Equal(got, want) {
		t.Fatalf("find *.go = %v, want %v", got, want)
	}
	if r.Path != "." || r.NextOffset != nil || r.Incomplete != "" {
		t.Fatalf("find *.go = %+v", r)
	}

	// Without wildcards the pattern is a case-insensitive substring of the path.
	if got := foundPaths(mustFind(t, ws, `{"pattern":"RUN/"}`)); !slices.Equal(got, []string{"internal/run/run.go:file", "internal/run/run_test.go:file"}) {
		t.Fatalf("find RUN/ = %v", got)
	}
	// A pattern with a slash matches the whole relative path.
	if got := foundPaths(mustFind(t, ws, `{"pattern":"internal/*/*_test.go"}`)); !slices.Equal(got, []string{"internal/run/run_test.go:file"}) {
		t.Fatalf("find path glob = %v", got)
	}
	// path narrows the search, and an inside symlink may be the start like in list.
	if got := foundPaths(mustFind(t, ws, `{"pattern":"*.go","path":"alias/run"}`)); !slices.Equal(got, []string{"alias/run/run.go:file", "alias/run/run_test.go:file"}) {
		t.Fatalf("find under alias = %v", got)
	}
	// An ignored directory is searched when it is named as the start.
	if got := foundPaths(mustFind(t, ws, `{"pattern":"*.go","path":".git"}`)); !slices.Equal(got, []string{".git/config.go:file"}) {
		t.Fatalf("find in .git = %v", got)
	}
}

func TestGrepReportsMatchingLinesWithinTheWorkspace(t *testing.T) {
	dir, outside := searchTree(t)
	write(t, filepath.Join(dir, "blob.bin"), "func Run\x00binary")
	ws := open(t, dir)

	r := mustGrep(t, ws, `{"pattern":"func Run"}`)
	want := []string{"internal/run/run.go:4:func Run() {}"}
	if got := grepLines(r); !slices.Equal(got, want) {
		t.Fatalf("grep = %v, want %v", got, want)
	}
	if r.FilesScanned != 4 || r.Incomplete != "" || r.NextOffset != nil {
		t.Fatalf("grep = %+v, want 4 text files scanned and a complete search", r)
	}
	out, _ := call(t, ws, "grep", `{"pattern":"SENTINEL"}`)
	if strings.Contains(out, "SENTINEL-SECRET") || strings.Contains(out, outside) {
		t.Fatalf("grep followed a symlink out of the workspace: %s", out)
	}

	// RE2 syntax, case folding with (?i), and a file name filter.
	if got := grepLines(mustGrep(t, ws, `{"pattern":"(?i)^# run$|^how","glob":"*.md"}`)); !slices.Equal(got, []string{"README.md:1:# Run", "README.md:2:how to run"}) {
		t.Fatalf("grep README = %v", got)
	}
	if got := grepLines(mustGrep(t, ws, `{"pattern":"Run\\(\\)","path":"internal/run/run_test.go"}`)); !slices.Equal(got, []string{"internal/run/run_test.go:3:func TestRun() { Run() }"}) {
		t.Fatalf("grep one file = %v", got)
	}
}

func TestSearchPagesResults(t *testing.T) {
	dir := t.TempDir()
	var body strings.Builder
	for i := range 250 {
		fmt.Fprintf(&body, "hit %d\n", i)
		write(t, filepath.Join(dir, fmt.Sprintf("f%03d.txt", i)), "x")
	}
	write(t, filepath.Join(dir, "hits.log"), body.String())
	ws := open(t, dir)

	var lines []string
	offset := int64(0)
	for pages := 0; ; pages++ {
		r := mustGrep(t, ws, fmt.Sprintf(`{"pattern":"^hit","offset":%d}`, offset))
		if len(r.Matches) == 0 || len(r.Matches) > localtools.SearchPageMatches || pages > 3 {
			t.Fatalf("page at %d has %d matches", offset, len(r.Matches))
		}
		lines = append(lines, grepLines(r)...)
		if r.NextOffset == nil {
			break
		}
		offset = *r.NextOffset
	}
	if len(lines) != 250 || lines[0] != "hits.log:1:hit 0" || lines[249] != "hits.log:250:hit 249" {
		t.Fatalf("paged grep returned %d lines, first %q", len(lines), lines[0])
	}

	r := mustFind(t, ws, `{"pattern":"f*.txt","offset":200}`)
	if len(r.Matches) != 50 || r.Matches[0].Path != "f200.txt" || r.NextOffset != nil {
		t.Fatalf("find page = %+v", r)
	}
}

func TestGrepBoundsLongLines(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "min.js"), strings.Repeat("é", 10000)+"needle"+strings.Repeat("x", 10000))
	ws := open(t, dir)
	r := mustGrep(t, ws, `{"pattern":"needle"}`)
	// The excerpt keeps the match, valid UTF-8 and the size bound.
	if len(r.Matches) != 1 || len(r.Matches[0].Text) > localtools.SearchLineBytes ||
		!strings.HasPrefix(r.Matches[0].Text, "é") || !strings.Contains(r.Matches[0].Text, "éneedlex") {
		t.Fatalf("long line match = %d bytes", len(r.Matches[0].Text))
	}
}

func TestSearchDeniesEscapesWithoutLeakingHostPaths(t *testing.T) {
	dir, outside := searchTree(t)
	ws := open(t, dir)
	for _, name := range []string{"find", "grep"} {
		for _, p := range []string{"..", outside, "outdir", "../" + filepath.Base(outside)} {
			wantErr(t, ws, name, fmt.Sprintf(`{"pattern":"leak","path":%q}`, p), "outside the workspace", dir, outside, "SENTINEL-SECRET")
		}
		wantErr(t, ws, name, `{"pattern":"x","path":"missing"}`, "not found", dir)
	}
	wantErr(t, ws, "find", `{"pattern":"x","path":"main.go"}`, "not a directory")
}

func TestSearchRejectsMalformedCalls(t *testing.T) {
	dir, _ := searchTree(t)
	ws := open(t, dir)
	for _, name := range []string{"find", "grep"} {
		for _, args := range []string{`{}`, `{"pattern":""}`, `{"pattern":"x","offset":-1}`, `{"pattern":"x","extra":1}`, `{"pattern":"x","path":""}`} {
			wantErr(t, ws, name, args, "invalid arguments")
		}
	}
	wantErr(t, ws, "grep", `{"pattern":"(unclosed"}`, "invalid arguments: pattern")
	wantErr(t, ws, "grep", `{"pattern":"x","glob":"[bad"}`, "invalid arguments: glob")
	wantErr(t, ws, "find", `{"pattern":"[bad"}`, "invalid arguments: pattern")
}

func TestSearchStopsAtLimitsAndReportsIt(t *testing.T) {
	dir, _ := searchTree(t)
	ws := open(t, dir)

	restore := localtools.SetSearchLimits(2, 1<<30, time.Minute)
	r := mustGrep(t, ws, `{"pattern":"package"}`)
	restore()
	if r.Incomplete != "entry_limit" || r.NextOffset != nil {
		t.Fatalf("grep over the entry limit = %+v", r)
	}

	restore = localtools.SetSearchLimits(1000, 10, time.Minute)
	r = mustGrep(t, ws, `{"pattern":"package"}`)
	restore()
	if r.Incomplete != "byte_limit" {
		t.Fatalf("grep over the byte limit = %+v", r)
	}

	restore = localtools.SetSearchLimits(1000, 1<<30, time.Nanosecond)
	f := mustFind(t, ws, `{"pattern":"*"}`)
	restore()
	if f.Incomplete != "deadline" {
		t.Fatalf("find past the deadline = %+v", f)
	}
}

func TestGrepSkipsLargeFiles(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "big.txt"), "needle\n"+strings.Repeat("x", localtools.MaxGrepFileBytes))
	write(t, filepath.Join(dir, "small.txt"), "needle\n")
	ws := open(t, dir)
	r := mustGrep(t, ws, `{"pattern":"needle"}`)
	if got := grepLines(r); !slices.Equal(got, []string{"small.txt:1:needle"}) || r.FilesSkipped != 1 {
		t.Fatalf("grep with a large file = %+v", r)
	}
}

func TestSearchStopsWhenCancelled(t *testing.T) {
	dir, _ := searchTree(t)
	ws := open(t, dir)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, name := range []string{"find", "grep"} {
		if out, err := ws.Call(ctx, name, json.RawMessage(`{"pattern":"x"}`)); err == nil || !strings.Contains(err.Error(), "cancelled") {
			t.Errorf("cancelled %s = %q, %v", name, out, err)
		}
	}
}
