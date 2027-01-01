// Package check decides whether a run can finish based on checks and plan steps.
package check

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const gitLimit = 2 * time.Second

// Fence is the set of paths on a plan task's Files line. Repo is the plan's
// repository top; Paths are absolute, with a "/" suffix for directories.
type Fence struct {
	Plan  string
	Task  int
	Repo  string
	Paths []string
}

var taskRef = regexp.MustCompile(`(?i)\btask\s+(\d+)\b`)

// PromptReference finds the single plan under a repository's docs/plans/ and
// the single task number a prompt names. Relative paths resolve against dir.
func PromptReference(prompt, dir string) (string, int, bool) {
	task := 0
	for _, m := range taskRef.FindAllStringSubmatch(prompt, -1) {
		n, err := strconv.Atoi(m[1])
		if err != nil || (task != 0 && n != task) {
			return "", 0, false
		}
		task = n
	}
	if task == 0 {
		return "", 0, false
	}
	plan := ""
	for _, cand := range append(codeSpans(prompt), strings.Fields(prompt)...) {
		p, ok := planReference(strings.TrimRight(cand, ".,;:)"), dir)
		if !ok {
			continue
		}
		if plan != "" && p != plan {
			return "", 0, false
		}
		plan = p
	}
	if plan == "" {
		return "", 0, false
	}
	return plan, task, true
}

func planReference(word, dir string) (string, bool) {
	if !strings.HasSuffix(word, ".md") {
		return "", false
	}
	if !filepath.IsAbs(word) {
		word = filepath.Join(dir, word)
	}
	resolved, err := filepath.EvalSymlinks(word)
	if err != nil {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitLimit)
	defer cancel()
	top, ok := repoTop(ctx, filepath.Dir(resolved))
	if !ok || !strings.HasPrefix(resolved, filepath.Join(top, "docs", "plans")+string(filepath.Separator)) {
		return "", false
	}
	return resolved, true
}

// LoadFence reads the first **Files:** line of "### Task <task>" in plan.
func LoadFence(plan string, task int) (*Fence, bool) {
	data, err := os.ReadFile(plan) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitLimit)
	defer cancel()
	top, ok := repoTop(ctx, filepath.Dir(plan))
	if !ok {
		return nil, false
	}
	line, ok := filesLine(string(data), task)
	if !ok {
		return nil, false
	}
	f := &Fence{Plan: plan, Task: task, Repo: top}
	for _, span := range codeSpans(line) {
		p := lineSuffix.ReplaceAllString(span, "")
		dirEntry := strings.HasSuffix(p, "/")
		if !filepath.IsAbs(p) {
			p = filepath.Join(top, p)
		}
		p = resolveLiteral(filepath.Clean(p))
		if dirEntry {
			p += "/"
		}
		f.Paths = append(f.Paths, filepath.ToSlash(p))
	}
	if len(f.Paths) == 0 {
		return nil, false
	}
	return f, true
}

var lineSuffix = regexp.MustCompile(`:\d+(-\d+)?$`)

func filesLine(src string, task int) (string, bool) {
	head := "### Task " + strconv.Itoa(task)
	var fence string
	in := false
	for _, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		if f := fenceOpen(trimmed); f != "" {
			fence = f
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			level := len(trimmed) - len(strings.TrimLeft(trimmed, "#"))
			if level <= 3 {
				rest, ok := strings.CutPrefix(trimmed, head)
				in = ok && (rest == "" || rest[0] == ':' || rest[0] == ' ')
			}
			continue
		}
		if in && strings.HasPrefix(stripListMarker(trimmed), "**Files:**") {
			return trimmed, true
		}
	}
	return "", false
}

// Contains reports whether path, absolute, lies inside the fence.
func (f *Fence) Contains(p string) bool {
	p = filepath.ToSlash(resolve(filepath.Clean(p)))
	repo := filepath.ToSlash(f.Repo)
	if strings.HasPrefix(p, repo+"/docs/plans/") {
		return true
	}
	for _, e := range f.Paths {
		switch {
		case strings.HasSuffix(e, "/"):
			if p == strings.TrimSuffix(e, "/") || strings.HasPrefix(p, e) {
				return true
			}
		case hasGlob(e):
			pat, rel := e, p
			if r, ok := strings.CutPrefix(e, repo+"/"); ok {
				var in bool
				if rel, in = strings.CutPrefix(p, repo+"/"); !in {
					continue
				}
				pat = r
			}
			if matchSegments(strings.Split(pat, "/"), strings.Split(rel, "/")) {
				return true
			}
		case p == e:
			return true
		}
	}
	return false
}

// resolveLiteral resolves symbolic links in the segments of p before its
// first glob segment and keeps the rest as written.
func resolveLiteral(p string) string {
	segs := strings.Split(p, string(filepath.Separator))
	for i, s := range segs {
		if hasGlob(s) {
			prefix := strings.Join(segs[:i], string(filepath.Separator))
			if prefix == "" {
				return p
			}
			return filepath.Join(append([]string{resolve(prefix)}, segs[i:]...)...)
		}
	}
	return resolve(p)
}

func hasGlob(s string) bool {
	return strings.ContainsAny(s, "*?[")
}

func matchSegments(pat, segs []string) bool {
	if len(pat) == 0 {
		return len(segs) == 0
	}
	if pat[0] == "**" {
		for i := 0; i <= len(segs); i++ {
			if matchSegments(pat[1:], segs[i:]) {
				return true
			}
		}
		return false
	}
	if len(segs) == 0 {
		return false
	}
	ok, err := path.Match(pat[0], segs[0])
	return err == nil && ok && matchSegments(pat[1:], segs[1:])
}

// resolve follows symbolic links in the longest existing prefix of p, so a
// path that doesn't exist yet compares like its parent directory.
func resolve(p string) string {
	rest := ""
	for {
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(resolved, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return filepath.Join(p, rest)
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

func codeSpans(s string) []string {
	var spans []string
	for {
		start := strings.IndexByte(s, '`')
		if start < 0 {
			return spans
		}
		n := 0
		for start+n < len(s) && s[start+n] == '`' {
			n++
		}
		body := s[start+n:]
		end := closingTicks(body, n)
		if end < 0 {
			s = body
			continue
		}
		if text := strings.TrimSpace(body[:end]); text != "" {
			spans = append(spans, text)
		}
		s = body[end+n:]
	}
}

func closingTicks(body string, n int) int {
	for i := 0; i < len(body); {
		j := strings.IndexByte(body[i:], '`')
		if j < 0 {
			return -1
		}
		k := i + j
		m := 0
		for k+m < len(body) && body[k+m] == '`' {
			m++
		}
		if m == n {
			return k
		}
		i = k + m
	}
	return -1
}

var readOnlyWords = map[string]bool{
	"rg": true, "grep": true, "fd": true, "find": true, "ls": true, "cat": true,
	"head": true, "tail": true, "wc": true, "tree": true,
}

var readOnlyGit = map[string]bool{
	"log": true, "show": true, "diff": true, "status": true, "grep": true, "blame": true,
}

var readTools = map[string]bool{
	"image": true, "read": true, "grep": true, "find": true, "ls": true, "multi_grep": true,
}

// IsReadCall reports whether a tool call only reads: one of the read tools,
// or bash with a read-only command.
func IsReadCall(name string, args json.RawMessage) bool {
	if readTools[name] {
		return true
	}
	if name != "bash" {
		return false
	}
	var in struct {
		Command string `json:"command"`
	}
	return json.Unmarshal(args, &in) == nil && ReadOnlyCommand(in.Command)
}

// ReadOnlyCommand reports whether every command word of a shell command is
// on the read-only list. Command substitution counts as not read-only.
func ReadOnlyCommand(cmd string) bool {
	parts, ok := shellParts(cmd)
	if !ok {
		return false
	}
	seen := false
	for _, words := range parts {
		for len(words) > 0 && assignment(words[0]) {
			words = words[1:]
		}
		if len(words) == 0 {
			continue
		}
		seen = true
		if words[0] == "git" {
			if !readOnlyGit[gitSubcommand(words[1:])] {
				return false
			}
			continue
		}
		if !readOnlyWords[words[0]] {
			return false
		}
	}
	return seen
}

func gitSubcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-C" || a == "-c" {
			i++
			continue
		}
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}

func assignment(word string) bool {
	name, _, ok := strings.Cut(word, "=")
	if !ok || name == "" {
		return false
	}
	for i, c := range name {
		if c != '_' && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// shellParts splits cmd into the words of each part between |, ||, &&, &,
// ;, and newlines outside quotes. It fails on unbalanced quotes, on command
// substitution, whose command words it can't see, and on output redirection
// to anything but /dev/null or another file descriptor.
func shellParts(cmd string) ([][]string, bool) { //nolint:gocognit // legacy state machine kept intact
	var parts [][]string
	var words []string
	var word strings.Builder
	inWord := false
	flushWord := func() {
		if inWord {
			words = append(words, word.String())
			word.Reset()
			inWord = false
		}
	}
	flushPart := func() {
		flushWord()
		parts = append(parts, words)
		words = nil
	}
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		switch c {
		case '\'':
			j := strings.IndexByte(cmd[i+1:], '\'')
			if j < 0 {
				return nil, false
			}
			word.WriteString(cmd[i+1 : i+1+j])
			inWord = true
			i += j + 1
		case '"':
			i++
			for ; i < len(cmd) && cmd[i] != '"'; i++ {
				if cmd[i] == '`' || (cmd[i] == '$' && i+1 < len(cmd) && cmd[i+1] == '(') {
					return nil, false
				}
				if cmd[i] == '\\' && i+1 < len(cmd) {
					i++
				}
				word.WriteByte(cmd[i])
			}
			if i >= len(cmd) {
				return nil, false
			}
			inWord = true
		case '\\':
			if i+1 < len(cmd) {
				i++
				word.WriteByte(cmd[i])
				inWord = true
			}
		case '`':
			return nil, false
		case '$':
			if i+1 < len(cmd) && cmd[i+1] == '(' {
				return nil, false
			}
			word.WriteByte(c)
			inWord = true
		case '(', ')', '<':
			if i+1 < len(cmd) && cmd[i+1] == '(' {
				return nil, false
			}
			word.WriteByte(c)
			inWord = true
		case ' ', '\t':
			flushWord()
		case '\n', ';':
			flushPart()
		case '|':
			if i+1 < len(cmd) && (cmd[i+1] == '|' || cmd[i+1] == '&') {
				i++
			}
			flushPart()
		case '&':
			if i > 0 && cmd[i-1] == '<' {
				word.WriteByte(c)
				inWord = true
				continue
			}
			if i+1 < len(cmd) && cmd[i+1] == '>' {
				flushWord()
				end, ok := redirect(cmd, i+1)
				if !ok {
					return nil, false
				}
				i = end
				continue
			}
			if i+1 < len(cmd) && cmd[i+1] == '&' {
				i++
			}
			flushPart()
		case '>':
			if fd := word.String(); inWord && strings.Trim(fd, "0123456789") == "" {
				word.Reset()
				inWord = false
			}
			flushWord()
			end, ok := redirect(cmd, i)
			if !ok {
				return nil, false
			}
			i = end
		default:
			word.WriteByte(c)
			inWord = true
		}
	}
	flushPart()
	return parts, true
}

// redirect reads the output redirection whose '>' is at cmd[i] and returns
// the index of its last byte; ok is false when it can write a file.
func redirect(cmd string, i int) (int, bool) {
	j := i + 1
	if j < len(cmd) && (cmd[j] == '>' || cmd[j] == '|') {
		j++
	}
	if j < len(cmd) && cmd[j] == '&' {
		k := j + 1
		for k < len(cmd) && (cmd[k] >= '0' && cmd[k] <= '9' || cmd[k] == '-') {
			k++
		}
		if k == j+1 || (k < len(cmd) && !strings.ContainsRune(" \t\n;|&<>()", rune(cmd[k]))) {
			return 0, false
		}
		return k - 1, true
	}
	for j < len(cmd) && (cmd[j] == ' ' || cmd[j] == '\t') {
		j++
	}
	k := j
	for k < len(cmd) && !strings.ContainsRune(" \t\n;|&<>()", rune(cmd[k])) {
		k++
	}
	return k - 1, cmd[j:k] == "/dev/null"
}
