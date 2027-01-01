package localtools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	SearchPageMatches = 100
	SearchLineBytes   = 300
	MaxGrepFileBytes  = 4 << 20

	searchPageBytes = 24 << 10
)

// Budgets of one find or grep call; variables so tests can lower them.
var (
	maxSearchEntries       = 50_000
	maxSearchBytes   int64 = 64 << 20
	searchDeadline         = 10 * time.Second
)

// ignoredDirs are not descended into below the search start: version control
// metadata and dependency or tool caches that are rarely the subject of a
// search and can be huge.
var ignoredDirs = map[string]bool{
	".git": true, ".hg": true, ".svn": true, ".jj": true,
	"node_modules": true, ".venv": true, "__pycache__": true,
}

type searchArgs struct {
	pattern, path, glob string
	offset              int64
}

func parseSearch(raw json.RawMessage, withGlob bool) (searchArgs, error) {
	var a struct {
		Pattern *string `json:"pattern"`
		Path    *string `json:"path"`
		Glob    *string `json:"glob"`
		Offset  *int64  `json:"offset"`
	}
	usage := `{"pattern": string, "path"?: string, "offset"?: non-negative integer}`
	if withGlob {
		usage = `{"pattern": string, "path"?: string, "glob"?: string, "offset"?: non-negative integer}`
	}
	if err := decode(raw, &a, usage); err != nil {
		return searchArgs{}, err
	}
	var s searchArgs
	switch {
	case a.Pattern == nil || *a.Pattern == "":
		return s, argError("pattern is required and must not be empty")
	case len(*a.Pattern) > maxPathBytes:
		return s, argError(fmt.Sprintf("pattern is longer than %d bytes", maxPathBytes))
	case a.Glob != nil && !withGlob:
		return s, argError("want a JSON object " + usage)
	case a.Glob != nil && (*a.Glob == "" || len(*a.Glob) > maxPathBytes):
		return s, argError("glob must not be empty or longer than 4096 bytes")
	case a.Offset != nil && *a.Offset < 0:
		return s, argError("offset must not be negative")
	}
	s.pattern, s.path = *a.Pattern, "."
	if a.Path != nil {
		if err := checkPath(a.Path); err != nil {
			return s, err
		}
		s.path = path.Clean(filepath.ToSlash(*a.Path))
	}
	if a.Glob != nil {
		s.glob = *a.Glob
	}
	if a.Offset != nil {
		s.offset = *a.Offset
	}
	return s, nil
}

func nameMatcher(pattern string) (func(string) bool, error) {
	if !strings.ContainsAny(pattern, `*?[\`) {
		lower := strings.ToLower(pattern)
		return func(rel string) bool { return strings.Contains(strings.ToLower(rel), lower) }, nil
	}
	if _, err := path.Match(pattern, ""); err != nil {
		return nil, err
	}
	whole := strings.Contains(pattern, "/")
	return func(rel string) bool {
		if !whole {
			rel = path.Base(rel)
		}
		ok, _ := path.Match(pattern, rel)
		return ok
	}, nil
}

type search struct {
	ws      *Workspace
	ctx     context.Context
	offset  int64
	seen    int64
	page    int
	bytes   int
	more    bool
	entries int
	read    int64
	scanned int
	skipped int
	stopped string
}

func (s *search) keep(n int) bool {
	s.seen++
	switch {
	case s.seen <= s.offset:
		return false
	case s.page < SearchPageMatches && s.bytes+n <= searchPageBytes:
		s.page++
		s.bytes += n
		return true
	}
	s.more = true
	return false
}

func (s *search) done() bool {
	if s.more || s.stopped != "" {
		return true
	}
	if s.ctx.Err() != nil {
		s.stopped = "deadline"
		return true
	}
	return false
}

// walk calls visit for each entry below the directory rel, in lexical
// order, descending into real directories that are not ignored. Symlinks are
// reported but never followed, and unreadable directories are counted as
// skipped. Every open goes through the Workspace root.
func (s *search) walk(rel string, visit func(rel string, t fs.FileMode)) {
	f, _, err := openKind(s.ws.root, filepath.FromSlash(rel), true)
	if err != nil {
		s.skipped++
		return
	}
	// Read at most one entry past the budget, so a huge directory cannot
	// exhaust memory.
	entries, err := f.ReadDir(maxSearchEntries - s.entries + 1)
	closeReadOnly(f)
	if err != nil && !errors.Is(err, io.EOF) {
		s.skipped++
		return
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	for _, e := range entries {
		if s.done() {
			return
		}
		if s.entries >= maxSearchEntries {
			s.stopped = "entry_limit"
			return
		}
		s.entries++
		child := path.Join(rel, e.Name())
		t := e.Type()
		visit(child, t)
		if t.IsDir() && !ignoredDirs[e.Name()] && len(child) < maxPathBytes && !s.done() {
			s.walk(child, visit)
		}
	}
}

func (w *Workspace) runSearch(ctx context.Context, offset int64, body func(*search)) (*search, error) {
	dctx, cancel := context.WithTimeout(ctx, searchDeadline)
	defer cancel()
	s := &search{ws: w, ctx: dctx, offset: offset}
	body(s)
	if ctx.Err() != nil {
		return nil, errCancelled
	}
	return s, nil
}

func (s *search) next() *int64 {
	if !s.more {
		return nil
	}
	n := s.offset + int64(s.page)
	return &n
}

type findMatch struct {
	Path string `json:"path"`
	Type string `json:"type"`
}

type findResult struct {
	Path       string      `json:"path"`
	Pattern    string      `json:"pattern"`
	Offset     int64       `json:"offset"`
	Matches    []findMatch `json:"matches"`
	NextOffset *int64      `json:"next_offset,omitempty"`
	Incomplete string      `json:"incomplete,omitempty"`
}

func (w *Workspace) find(ctx context.Context, raw json.RawMessage) (any, error) {
	a, err := parseSearch(raw, false)
	if err != nil {
		return nil, err
	}
	match, err := nameMatcher(a.pattern)
	if err != nil {
		return nil, argError("pattern is not a valid glob")
	}
	f, _, err := openKind(w.root, filepath.FromSlash(a.path), true)
	if err != nil {
		return nil, err
	}
	closeReadOnly(f)
	res := findResult{Path: a.path, Pattern: a.pattern, Offset: a.offset, Matches: []findMatch{}}
	s, err := w.runSearch(ctx, a.offset, func(s *search) {
		s.walk(a.path, func(rel string, t fs.FileMode) {
			if match(rel) && s.keep(len(rel)+32) {
				res.Matches = append(res.Matches, findMatch{Path: rel, Type: entryType(t)})
			}
		})
	})
	if err != nil {
		return nil, err
	}
	res.NextOffset, res.Incomplete = s.next(), s.stopped
	return res, nil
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
	FilesSkipped int         `json:"files_skipped,omitempty"`
	NextOffset   *int64      `json:"next_offset,omitempty"`
	Incomplete   string      `json:"incomplete,omitempty"`
}

func (w *Workspace) grep(ctx context.Context, raw json.RawMessage) (any, error) {
	a, err := parseSearch(raw, true)
	if err != nil {
		return nil, err
	}
	re, err := regexp.Compile(a.pattern)
	if err != nil {
		return nil, argError("pattern is not a valid RE2 regular expression")
	}
	filter := func(string) bool { return true }
	if a.glob != "" {
		if filter, err = nameMatcher(a.glob); err != nil {
			return nil, argError("glob is not a valid glob")
		}
	}
	start := filepath.FromSlash(a.path)
	if filepath.IsAbs(start) || filepath.VolumeName(start) != "" {
		return nil, errOutside
	}
	fi, err := w.root.Stat(start)
	if err != nil {
		return nil, accessError(err)
	}
	res := grepResult{Path: a.path, Pattern: a.pattern, Offset: a.offset, Matches: []grepMatch{}}
	s, err := w.runSearch(ctx, a.offset, func(s *search) {
		file := func(rel string) {
			if filter(rel) {
				s.grepFile(rel, re, func(m grepMatch) { res.Matches = append(res.Matches, m) })
			}
		}
		if !fi.IsDir() {
			s.entries++
			file(a.path)
			return
		}
		s.walk(a.path, func(rel string, t fs.FileMode) {
			if t.IsRegular() {
				file(rel)
			}
		})
	})
	if err != nil {
		return nil, err
	}
	res.FilesScanned, res.FilesSkipped = s.scanned, s.skipped
	res.NextOffset, res.Incomplete = s.next(), s.stopped
	return res, nil
}

func (s *search) grepFile(rel string, re *regexp.Regexp, emit func(grepMatch)) {
	f, fi, err := openKind(s.ws.root, filepath.FromSlash(rel), false)
	if err != nil {
		s.skipped++
		return
	}
	defer closeReadOnly(f)
	if fi.Size() > MaxGrepFileBytes {
		s.skipped++
		return
	}
	if s.read+fi.Size() > maxSearchBytes {
		s.stopped = "byte_limit"
		return
	}
	b, err := io.ReadAll(io.LimitReader(f, MaxGrepFileBytes+1))
	if err != nil || len(b) > MaxGrepFileBytes {
		s.skipped++
		return
	}
	s.read += int64(len(b))
	if bytes.IndexByte(b, 0) >= 0 {
		return
	}
	s.scanned++
	for n := 1; len(b) > 0; n++ {
		if n%4096 == 0 && s.done() {
			return
		}
		line := b
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line, b = b[:i], b[i+1:]
		} else {
			b = nil
		}
		line = bytes.TrimSuffix(line, []byte{'\r'})
		loc := re.FindIndex(line)
		if loc == nil {
			continue
		}
		text := excerpt(line, loc[0])
		if s.keep(len(rel) + len(text) + 32) {
			emit(grepMatch{Path: rel, Line: n, Text: text})
		}
		if s.done() {
			return
		}
	}
}

// excerpt returns line, or for a long line a window of at most
// SearchLineBytes starting shortly before the match at start, as valid
// UTF-8 that never splits a character.
func excerpt(line []byte, start int) string {
	if len(line) > SearchLineBytes {
		from := max(0, start-SearchLineBytes/4)
		for from < len(line) && from > 0 && !utf8.RuneStart(line[from]) {
			from++
		}
		line = trimPartialRune(line[from:min(len(line), from+SearchLineBytes)])
	}
	return strings.ToValidUTF8(string(line), "?")
}
