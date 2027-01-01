package tui

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const maxHistory = 1000

// History holds submitted prompts, newest last. The file has one JSON string
// per line, so entries can span lines.
type History struct {
	mu      sync.Mutex
	path    string
	entries []string
	lines   int
}

// LoadHistory reads the history file at path. A missing or unreadable file
// gives an empty history; an empty path keeps the history in memory only.
func LoadHistory(path string) *History {
	h := &History{path: path}
	if path == "" {
		return h
	}
	f, err := os.Open(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return h
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for sc.Scan() {
		h.lines++
		var s string
		if json.Unmarshal(sc.Bytes(), &s) == nil && s != "" {
			h.entries = append(h.entries, s)
		}
	}
	if len(h.entries) > maxHistory {
		h.entries = slicesTail(h.entries, maxHistory)
	}
	return h
}

// Add appends entry unless it is blank or repeats the newest entry. The file
// is rewritten with the newest entries when it has grown to twice the limit.
func (h *History) Add(entry string) {
	if h == nil || strings.TrimSpace(entry) == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if n := len(h.entries); n > 0 && h.entries[n-1] == entry {
		return
	}
	h.entries = append(h.entries, entry)
	if len(h.entries) > maxHistory {
		h.entries = slicesTail(h.entries, maxHistory)
	}
	if h.path == "" {
		return
	}
	line, _ := json.Marshal(entry)
	if os.MkdirAll(filepath.Dir(h.path), 0o700) != nil {
		return
	}
	f, err := os.OpenFile(h.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return
	}
	_, err = f.Write(append(line, '\n'))
	_ = f.Close()
	if err != nil {
		return
	}
	h.lines++
	if h.lines > 2*maxHistory {
		h.rewrite()
	}
}

func (h *History) rewrite() {
	var b bytes.Buffer
	for _, e := range h.entries {
		line, _ := json.Marshal(e)
		b.Write(line)
		b.WriteByte('\n')
	}
	tmp := h.path + ".tmp"
	if os.WriteFile(tmp, b.Bytes(), 0o600) != nil {
		return
	}
	if os.Rename(tmp, h.path) == nil {
		h.lines = len(h.entries)
	}
}

func (h *History) len() int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.entries)
}

func (h *History) at(i int) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.entries[i]
}

func slicesTail(s []string, n int) []string {
	return append([]string(nil), s[len(s)-n:]...)
}
