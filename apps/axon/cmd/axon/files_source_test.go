package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/tui"
)

func TestRankPaths(t *testing.T) {
	paths := []string{
		"docs/interactive-notes.md",
		"cmd/axon/interactive.go",
		"cmd/axon/main.go",
		"internal/tui/frame.go",
		"internal/tui/interesting.go",
		"README.md",
		"a/i/n/t/e/r.go",
	}
	cases := []struct {
		query string
		want  []string
	}{
		{"inter", []string{"cmd/axon/interactive.go", "docs/interactive-notes.md", "internal/tui/interesting.go", "internal/tui/frame.go", "a/i/n/t/e/r.go"}},
		{"INTERACTIVE", []string{"cmd/axon/interactive.go", "docs/interactive-notes.md"}},
		{"interactve", []string{"cmd/axon/interactive.go", "docs/interactive-notes.md"}},
		{"tui/fra", []string{"internal/tui/frame.go"}},
		{"readme", []string{"README.md"}},
		{"zzz", nil},
	}
	for _, c := range cases {
		got := rankPaths(paths, c.query, 50)
		if !slices.Equal(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.query, got, c.want)
		}
	}
	if got := rankPaths(paths, "inter", 2); len(got) != 2 {
		t.Errorf("max not applied: %q", got)
	}
}

func TestRankPathsEmptyQueryIsByPath(t *testing.T) {
	in := []string{"b.go", "a/z.go", "a.go"}
	got := rankPaths(in, "", 2)
	if !slices.Equal(got, []string{"a.go", "a/z.go"}) {
		t.Errorf("got %q", got)
	}
	if in[0] != "b.go" {
		t.Errorf("input reordered: %q", in)
	}
}

func TestRankPathsTiers(t *testing.T) {
	got := rankPaths([]string{"x/abc_def.go", "x/a_b_c.go", "abc/other.go", "x/abcd.go"}, "abc", 10)
	want := []string{"x/abcd.go", "x/abc_def.go", "abc/other.go", "x/a_b_c.go"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestFileQueueKeepsOneInFlightAndTheLatest(t *testing.T) {
	var q fileQueue
	job, ok := q.Submit("a")
	if !ok || job.query != "a" {
		t.Fatalf("first submit starts: %+v %v", job, ok)
	}
	for _, s := range []string{"ab", "abc", "abcd"} {
		if _, ok := q.Submit(s); ok {
			t.Fatalf("%q started while one was in flight", s)
		}
	}
	fresh, next, more := q.Finish(job.seq)
	if fresh || !more || next.query != "abcd" {
		t.Fatalf("finish: fresh %v next %+v more %v", fresh, next, more)
	}
	if _, ok := q.Submit("abcde"); ok {
		t.Fatal("started while the pending query runs")
	}
	fresh, next, more = q.Finish(next.seq)
	if fresh || !more || next.query != "abcde" {
		t.Fatalf("finish 2: fresh %v next %+v more %v", fresh, next, more)
	}
	fresh, _, more = q.Finish(next.seq)
	if !fresh || more {
		t.Fatalf("the last result is fresh: %v %v", fresh, more)
	}
	if _, ok := q.Submit("x"); !ok {
		t.Fatal("idle queue starts the next query")
	}
}

func TestFileQueueInvalidateDropsResults(t *testing.T) {
	var q fileQueue
	job, _ := q.Submit("a")
	q.Submit("ab")
	q.Invalidate()
	fresh, _, more := q.Finish(job.seq)
	if fresh || more {
		t.Errorf("after invalidate: fresh %v more %v", fresh, more)
	}
}

func TestFileQueueDrivesFakeSearch(t *testing.T) {
	var q fileQueue
	var mu sync.Mutex
	var ran []string
	release := make(chan struct{})
	results := make(chan fileResult)
	search := func(query string) ([]string, error) {
		mu.Lock()
		ran = append(ran, query)
		mu.Unlock()
		<-release
		return []string{query + ".go"}, nil
	}
	start := func(j fileJob) {
		go func() {
			p, err := search(j.query)
			results <- fileResult{j.seq, p, err}
		}()
	}
	if j, ok := q.Submit("a"); ok {
		start(j)
	}
	for _, s := range []string{"ab", "abc"} {
		if j, ok := q.Submit(s); ok {
			start(j)
		}
	}
	var shown []string
	for i := 0; i < 2; i++ {
		release <- struct{}{}
		select {
		case r := <-results:
			fresh, next, more := q.Finish(r.seq)
			if more {
				start(next)
			}
			if fresh {
				shown = append(shown, r.paths[0])
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no result")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(ran, []string{"a", "abc"}) || !slices.Equal(shown, []string{"abc.go"}) {
		t.Errorf("ran %q, shown %q", ran, shown)
	}
}

func TestFdSourceListsOnceAndReportsMissingFd(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	f := &fdSource{dir: t.TempDir()}
	_, err := f.Find(context.Background(), "x")
	if !errors.Is(err, errNoFileSearch) || !strings.Contains(err.Error(), "fsearch or fd") {
		t.Errorf("err %v", err)
	}
}

func TestListFilesHonorsGitignoreAndSkipsGit(t *testing.T) {
	if _, err := exec.LookPath("fd"); err != nil {
		t.Skip("fd is not installed")
	}
	dir := t.TempDir()
	for name, body := range map[string]string{
		".gitignore": "ignored.txt\n", "ignored.txt": "x", "keep/a b.go": "x", ".git/config": "x", ".env": "x",
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := listFiles(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if want := []string{".env", ".gitignore", "keep/a b.go"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestCDCompletionDispatchesTheSelectedPath(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	cases := []struct {
		text, dest string
	}{
		{"/cd ax", "/tmp/axon"},
		{"/cd   ax", "/tmp/axon"},
		{"/cd\t\tax", "/tmp/axon"},
		{"/cd \t ../ax", "/tmp/axon"},
		{"/cd  ~/My Projects/ax", "/Users/me/My Projects/axon"},
	}
	for _, c := range cases {
		tok, ok := tui.FindCDToken(c.text, len(c.text))
		if !ok || tok.First {
			t.Fatalf("%q: token %+v %v", c.text, tok, ok)
		}
		it := dirItem(c.dest)
		if it.Label != c.dest+"/" || it.Value != c.dest || it.Args || it.Note {
			t.Fatalf("%q: item %+v", c.dest, it)
		}
		text, cur := tui.ApplyCompletion(c.text, tok, it.Value, it.Args)
		if cur != len(text) || strings.HasSuffix(text, " ") {
			t.Errorf("%q: completed to %q at %d", c.text, text, cur)
		}
		name, args, ok := app.Command(strings.TrimSpace(text))
		if !ok || name != "cd" || args != c.dest {
			t.Errorf("%q: dispatches %q %q %v, want cd %q", c.text, name, args, ok, c.dest)
		}
	}
}
