package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
)

// Info describes a saved session.
type Info struct {
	ID        string
	Path      string
	Cwd       string
	Created   time.Time
	Modified  time.Time
	FirstUser string // first user message, cut to 80 characters
	Parent    string // id of the parent session; empty for top-level sessions
}

// Latest returns the most recently modified session for cwd.
func Latest(root, cwd string) (string, bool) {
	files, err := sessionFiles(root, cwd)
	if err != nil || len(files) == 0 {
		return "", false
	}
	for _, f := range files {
		if !hasParent(f.path) {
			return f.path, true
		}
	}
	return "", false
}

// List returns the stored sessions under root, with paths relative to cwd.
func List(root, cwd string) ([]Info, error) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	files, err := sessionFiles(root, cwd)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, nil
	}
	type result struct {
		info Info
		ok   bool
	}
	results := make([]result, len(files))
	workers := min(runtime.GOMAXPROCS(0), len(files))
	if workers <= 1 {
		for i, f := range files {
			if info, err := readInfo(f.path); err == nil && info.Parent == "" {
				info.Modified = f.modified
				results[i] = result{info: info, ok: true}
			}
		}
	} else {
		var next atomic.Int64
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for {
					i := int(next.Add(1) - 1)
					if i >= len(files) {
						return
					}
					f := files[i]
					if info, err := readInfo(f.path); err == nil && info.Parent == "" {
						info.Modified = f.modified
						results[i] = result{info: info, ok: true}
					}
				}
			}()
		}
		wg.Wait()
	}
	infos := make([]Info, 0, len(files))
	for _, r := range results {
		if r.ok {
			infos = append(infos, r.info)
		}
	}
	return infos, nil
}

type sessionFile struct {
	path     string
	modified time.Time
}

// sessionFiles returns all .jsonl files for cwd, newest first, without opening them.
func sessionFiles(root, cwd string) ([]sessionFile, error) {
	dir := filepath.Join(root, "sessions", encodeCwd(cwd))
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	files := make([]sessionFile, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, sessionFile{path: filepath.Join(dir, e.Name()), modified: fi.ModTime()})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modified.After(files[j].modified) })
	return files, nil
}

func hasParent(path string) bool {
	f, err := os.Open(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	h, _, err := readHeader(bufio.NewReader(f))
	return err == nil && h.Parent != ""
}

// Find returns the session file with the given id, whatever its directory or
// parent. The sessions of cwd, when not empty, are looked at first, which
// spares reading every other directory in the common case.
func Find(root, cwd, id string) (string, bool) {
	if id == "" || filepath.Base(id) != id || strings.ContainsAny(id, "*?[\\") {
		return "", false
	}
	suffix := "_" + id + ".jsonl"
	if cwd != "" {
		if p, ok := findInDir(filepath.Join(root, "sessions", encodeCwd(cwd)), suffix); ok {
			return p, true
		}
	}
	base := filepath.Join(root, "sessions")
	f, err := os.Open(base) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return "", false
	}
	dirs, err := f.Readdirnames(0)
	_ = f.Close()
	if err != nil {
		return "", false
	}
	for _, name := range dirs {
		if p, ok := findInDir(filepath.Join(base, name), suffix); ok {
			return p, true
		}
	}
	return "", false
}

func findInDir(dir, suffix string) (string, bool) {
	f, err := os.Open(dir) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return "", false
	}
	names, err := f.Readdirnames(0)
	_ = f.Close()
	if err != nil {
		return "", false
	}
	for _, name := range names {
		if strings.HasSuffix(name, suffix) {
			return filepath.Join(dir, name), true
		}
	}
	return "", false
}

// FindEntry returns the first entry of kind in the log file at path,
// reading it line by line.
func FindEntry(path, kind string) (Entry, bool, error) {
	f, err := os.Open(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return Entry{}, false, err
	}
	defer func() { _ = f.Close() }()
	r := bufio.NewReader(f)
	if _, _, err := readHeader(r); err != nil {
		return Entry{}, false, fmt.Errorf("%s: %w", path, err)
	}
	kindToken := []byte(`"` + kind + `"`)
	var line []byte
	for {
		line, err = readLine(r, line[:0])
		if err != nil {
			if errors.Is(err, io.EOF) {
				return Entry{}, false, nil
			}
			return Entry{}, false, err
		}
		if !bytes.Contains(line, kindToken) {
			continue
		}
		var probe struct {
			Kind string `json:"kind"`
		}
		if json.Unmarshal(line, &probe) != nil || probe.Kind != kind {
			continue
		}
		var e Entry
		if json.Unmarshal(line, &e) == nil {
			return e, true, nil
		}
	}
}

var userRoleToken = []byte(`"user"`)

func readInfo(path string) (Info, error) {
	f, err := os.Open(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return Info{}, err
	}
	defer func() { _ = f.Close() }()
	r := bufio.NewReader(f)
	h, _, err := readHeader(r)
	if err != nil {
		return Info{}, err
	}
	info := Info{ID: h.ID, Path: path, Cwd: h.Cwd, Created: h.Time, Parent: h.Parent}
	if h.Parent != "" {
		return info, nil
	}
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			break
		}
		if !bytes.Contains(line, userRoleToken) {
			continue
		}
		var e Entry
		if json.Unmarshal(line, &e) != nil || e.Kind != KindMessage || e.Message == nil || e.Message.Role != core.RoleUser {
			continue
		}
		info.FirstUser = cut(strings.Join(strings.Fields(e.Message.Text()), " "), 80)
		break
	}
	return info, nil
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
