package files

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tools"
	"github.com/cheetahbyte/axon/internal/tools/truncate"
)

const grepMaxLineLength = 500

type grepTool struct{}

// ReplaySafe opts in to rerunning an interrupted call on continue: it only reads.
func (grepTool) ReplaySafe() bool { return true }

func (grepTool) Spec() core.ToolSpec {
	return core.ToolSpec{
		Name:        "grep",
		Description: "Search file contents for a pattern. Supports output_mode: 'content' (default, matching lines with paths and line numbers), 'files_with_matches' (unique file paths), or 'count' (match count per file). Paths are relative to the working directory. Respects .gitignore. Output is truncated to 100 matches or 50KB (whichever is hit first). Long lines are truncated to 500 chars.",
		Schema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "pattern": {"type": "string", "description": "Search pattern (regex or literal string)"},
    "path": {"type": "string", "description": "Directory or file to search (default: current directory)"},
    "glob": {"type": "string", "description": "Filter files by glob pattern, relative to path, e.g. '*.ts', 'src/**/*.ts' or '**/*.spec.ts'. A pattern without '/' matches file names at any depth"},
    "output_mode": {"type": "string", "enum": ["content", "files_with_matches", "count"], "description": "Output mode: 'content' (default) shows matching lines, 'files_with_matches' shows unique file paths, 'count' shows match counts per file"},
    "ignoreCase": {"type": "boolean", "description": "Case-insensitive search (default: false)"},
    "literal": {"type": "boolean", "description": "Treat pattern as literal string instead of regex (default: false)"},
    "context": {"type": "number", "description": "Number of lines to show before and after each match (default: 0, content mode only)"},
    "limit": {"type": "number", "description": "Maximum number of matches (or files in files_with_matches/count mode) to return (default: 100)"}
  },
  "required": ["pattern"]
}`),
	}
}

type rgText struct {
	Text  string `json:"text"`
	Bytes string `json:"bytes"`
}

func (t rgText) decode() string {
	if t.Text != "" {
		return t.Text
	}
	if t.Bytes != "" {
		if b, err := base64.StdEncoding.DecodeString(t.Bytes); err == nil {
			return string(b)
		}
	}
	return ""
}

type rgEvent struct {
	Type string `json:"type"`
	Data struct {
		Path       rgText `json:"path"`
		Lines      rgText `json:"lines"`
		LineNumber int    `json:"line_number"`
	} `json:"data"`
}

func (grepTool) Run(ctx context.Context, env core.ToolEnv, raw json.RawMessage) core.ToolResult { //nolint:gocognit // legacy state machine kept intact
	var a struct {
		Pattern    string   `json:"pattern"`
		Path       string   `json:"path"`
		Glob       string   `json:"glob"`
		OutputMode string   `json:"output_mode"`
		IgnoreCase bool     `json:"ignoreCase"`
		Literal    bool     `json:"literal"`
		Context    *float64 `json:"context"`
		Limit      *float64 `json:"limit"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return core.ErrorResult("Invalid arguments: " + err.Error())
	}
	mode := a.OutputMode
	if mode == "" {
		mode = "content"
	}
	if mode != "content" && mode != "files_with_matches" && mode != "count" {
		return core.ErrorResult("Invalid output_mode: " + mode)
	}
	rg, err := exec.LookPath("rg")
	if err != nil {
		return core.ErrorResult("ripgrep (rg) is not installed or not on PATH. Install ripgrep to use grep.")
	}
	if a.Path == "" {
		a.Path = "."
	}
	searchPath := tools.ResolvePath(env.Cwd, a.Path)
	info, err := os.Stat(searchPath)
	if err != nil {
		return core.ErrorResult("Path not found: " + searchPath)
	}
	isDir := info.IsDir()
	ctxLines := 0
	if a.Context != nil && *a.Context > 0 {
		ctxLines = int(*a.Context)
	}
	limit := limitOr(a.Limit, 100)

	args := []string{"--no-config", "--json", "--line-number", "--color=never", "--hidden", "--glob", "!.git"}
	if a.IgnoreCase {
		args = append(args, "--ignore-case")
	}
	if a.Literal {
		args = append(args, "--fixed-strings")
	}
	if a.Glob != "" {
		g := a.Glob
		neg := strings.HasPrefix(g, "!")
		g = strings.TrimPrefix(g, "!")
		for strings.HasPrefix(g, "./") {
			g = strings.TrimPrefix(g, "./")
		}
		if neg {
			g = "!" + g
		}
		args = append(args, "--glob", g)
	}
	if ctxLines > 0 && mode == "content" {
		args = append(args, "--context", strconv.Itoa(ctxLines))
	}
	target := searchPath
	if isDir {
		target = "."
	}
	args = append(args, "--", a.Pattern, target)

	cmd := exec.CommandContext(ctx, rg, args...) // #nosec G204 -- invokes rg located on PATH without a shell
	if isDir {
		cmd.Dir = searchPath
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return core.ErrorResult("Failed to run ripgrep: " + err.Error())
	}
	if err := cmd.Start(); err != nil {
		return core.ErrorResult("Failed to run ripgrep: " + err.Error())
	}

	formatPath := func(p string) string {
		abs := p
		if isDir {
			abs = filepath.Join(searchPath, p)
		} else if !filepath.IsAbs(abs) {
			abs = searchPath
		}
		if env.Cwd != "" {
			if rel, err := filepath.Rel(env.Cwd, abs); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
				return filepath.ToSlash(rel)
			}
		}
		if isDir {
			if rel, err := filepath.Rel(searchPath, abs); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
				return filepath.ToSlash(rel)
			}
		}
		return filepath.Base(p)
	}

	var (
		outLines       []string
		outBytes       int
		matchCount     int
		matchLimitHit  bool
		linesTruncated bool
		limitHit       bool
		trailingEnd    int
		lastFile       string
		killedForLimit bool
		done           bool
		fileOrder      []string
		fileCounts     = map[string]int{}
	)
	push := func(file string, n int, text string, isMatch bool) {
		lastFile = file
		text = strings.TrimRight(text, "\r\n")
		if r := []rune(text); len(r) > grepMaxLineLength {
			text = string(r[:grepMaxLineLength]) + "... [truncated]"
			linesTruncated = true
		}
		var line string
		if isMatch {
			line = fmt.Sprintf("%s:%d: %s", formatPath(file), n, text)
		} else {
			line = fmt.Sprintf("%s-%d- %s", formatPath(file), n, text)
		}
		if outBytes-1 <= truncate.MaxBytes {
			outLines = append(outLines, line)
		}
		outBytes += len(line) + 1
	}

	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 64*1024*1024)
	for sc.Scan() && !done {
		var ev rgEvent
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		isMatch := ev.Type == "match"
		if !isMatch && ev.Type != "context" {
			continue
		}
		file := ev.Data.Path.decode()
		n := ev.Data.LineNumber
		if file == "" || n == 0 {
			continue
		}
		if mode != "content" {
			if !isMatch {
				continue
			}
			formatted := formatPath(file)
			if _, seen := fileCounts[formatted]; !seen {
				if len(fileOrder) >= limit {
					matchLimitHit = true
					if mode == "files_with_matches" {
						done = true
						killedForLimit = true
						continue
					}
					continue
				}
				fileOrder = append(fileOrder, formatted)
			}
			fileCounts[formatted]++
			matchCount++
			continue
		}
		text := ev.Data.Lines.decode()
		if !limitHit {
			push(file, n, text, isMatch)
			if !isMatch {
				continue
			}
			matchCount++
			if matchCount >= limit {
				limitHit = true
				trailingEnd = n + ctxLines
			}
			continue
		}
		inWindow := file == lastFile && n <= trailingEnd
		if inWindow {
			push(file, n, text, false)
		}
		if isMatch {
			matchLimitHit = true
		}
		if matchLimitHit && (!inWindow || n >= trailingEnd) {
			done = true
			killedForLimit = true
		}
	}
	if killedForLimit {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return core.ErrorResult("Operation aborted")
	}
	if !killedForLimit && waitErr != nil {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) && (ee.ExitCode() == 1 || (ee.ExitCode() == 2 && matchCount > 0)) {
			waitErr = nil
		}
	}
	if !killedForLimit && waitErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = waitErr.Error()
		}
		return core.ErrorResult(msg)
	}
	if matchCount == 0 {
		return core.TextResult("No matches found")
	}

	switch mode {
	case "files_with_matches":
		outLines = fileOrder
	case "count":
		outLines = make([]string, 0, len(fileOrder))
		for _, f := range fileOrder {
			outLines = append(outLines, fmt.Sprintf("%s: %d", f, fileCounts[f]))
		}
	}

	tr := truncate.Head(strings.Join(outLines, "\n"), math.MaxInt, truncate.MaxBytes)
	out := tr.Text
	var notices []string
	if matchLimitHit {
		unit := "matches"
		if mode != "content" {
			unit = "files"
		}
		notices = append(notices, fmt.Sprintf("%d %s limit reached. Use limit=%d for more, or refine pattern", limit, unit, limit*2))
	}
	if tr.Truncated {
		notices = append(notices, truncate.FormatSize(truncate.MaxBytes)+" limit reached")
	}
	if linesTruncated {
		notices = append(notices, fmt.Sprintf("Some lines truncated to %d chars. Inspect the file for full lines", grepMaxLineLength))
	}
	if len(notices) > 0 {
		out += "\n\n[" + strings.Join(notices, ". ") + "]"
	}
	return core.TextResult(out)
}
