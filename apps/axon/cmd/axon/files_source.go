package main

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const (
	fileFetch   = 50
	fdMaxPaths  = 20000
	errNoSearch = "install fsearch or fd to complete @files"
)

var errNoFileSearch = errors.New(errNoSearch)

// fileJob is one query for the file menu; seq says which request it was.
type fileJob struct {
	seq   int
	query string
}

// fileQueue keeps at most one query running and remembers only the latest
// one asked meanwhile. It is used from the loop's goroutine alone.
type fileQueue struct {
	latest int
	busy   bool
	want   bool
	query  string
}

// Submit registers query as the latest one. It returns the job to start
// when nothing is running; otherwise the query waits, replacing any earlier
// one that waited.
func (q *fileQueue) Submit(query string) (fileJob, bool) {
	q.latest++
	if q.busy {
		q.want, q.query = true, query
		return fileJob{}, false
	}
	q.busy = true
	return fileJob{q.latest, query}, true
}

// Finish records that the job seq ended. fresh says its result still answers
// the latest query; next is the waiting query to start, if any.
func (q *fileQueue) Finish(seq int) (fresh bool, next fileJob, more bool) {
	fresh = seq == q.latest
	q.busy = false
	if q.want {
		q.want, q.busy = false, true
		return fresh, fileJob{q.latest, q.query}, true
	}
	return fresh, fileJob{}, false
}

// Invalidate makes the results of everything asked so far stale and drops
// the waiting query.
func (q *fileQueue) Invalidate() {
	q.latest++
	q.want = false
}

// rankPaths returns up to max of paths that match query, best first: names
// that start with the query, names that contain it, paths that contain it,
// then paths that hold its characters in order. Ties go to the shorter path.
// An empty query gives the first paths in order.
func rankPaths(paths []string, query string, limit int) []string {
	if query == "" {
		out := slices.Clone(paths)
		slices.Sort(out)
		return out[:min(len(out), limit)]
	}
	q := strings.ToLower(query)
	type hit struct {
		path string
		tier int
	}
	var hits []hit
	for _, p := range paths {
		l := strings.ToLower(p)
		name := l[strings.LastIndexByte(l, '/')+1:]
		tier := -1
		switch {
		case strings.HasPrefix(name, q):
			tier = 0
		case strings.Contains(name, q):
			tier = 1
		case strings.Contains(l, q):
			tier = 2
		case subsequence(name, q):
			tier = 3
		case subsequence(l, q):
			tier = 4
		}
		if tier >= 0 {
			hits = append(hits, hit{p, tier})
		}
	}
	slices.SortFunc(hits, func(a, b hit) int {
		if a.tier != b.tier {
			return a.tier - b.tier
		}
		if len(a.path) != len(b.path) {
			return len(a.path) - len(b.path)
		}
		return strings.Compare(a.path, b.path)
	})
	out := make([]string, 0, min(len(hits), limit))
	for _, h := range hits[:min(len(hits), limit)] {
		out = append(out, h.path)
	}
	return out
}

func subsequence(s, sub string) bool {
	rest := []rune(sub)
	for _, r := range s {
		if len(rest) > 0 && r == rest[0] {
			rest = rest[1:]
		}
	}
	return len(rest) == 0
}

// fdSource lists the files of dir with fd once and ranks that list for each
// query. It lives as long as the menu stays open.
type fdSource struct {
	dir string

	mu     sync.Mutex
	loaded bool
	paths  []string
	err    error
}

func (f *fdSource) Find(ctx context.Context, query string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.loaded {
		f.paths, f.err = listFiles(ctx, f.dir)
		f.loaded = f.err == nil
	}
	if f.err != nil {
		return nil, f.err
	}
	return rankPaths(f.paths, query, fileFetch), nil
}

func listFiles(ctx context.Context, dir string) ([]string, error) {
	fd, err := exec.LookPath("fd")
	if err != nil {
		return nil, errNoFileSearch
	}
	cmd := exec.CommandContext(ctx, fd, "--color=never", "--hidden", "--exclude", ".git", "--no-require-git", // #nosec G204 -- fd binary located on PATH with fixed flags
		"--type", "f", "--max-results", strconv.Itoa(fdMaxPaths))
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimPrefix(strings.TrimRight(line, "\r"), "./"); line != "" {
			paths = append(paths, line)
		}
	}
	return paths, nil
}
