package files

import (
	"bufio"
	"context"
	"encoding/json"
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

type findTool struct{}

// ReplaySafe opts in to rerunning an interrupted call on continue: it only reads.
func (findTool) ReplaySafe() bool { return true }

func (findTool) Spec() core.ToolSpec {
	return core.ToolSpec{
		Name:        "find",
		Description: "Search for files by glob pattern. Returns matching file paths relative to the working directory. Respects .gitignore. Output is truncated to 1000 results or 50KB (whichever is hit first).",
		Schema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "pattern": {"type": "string", "description": "Glob pattern to match files, e.g. '*.ts', '**/*.json', or 'src/**/*.spec.ts'"},
    "path": {"type": "string", "description": "Directory to search in (default: current directory)"},
    "limit": {"type": "number", "description": "Maximum number of results (default: 1000)"}
  },
  "required": ["pattern"]
}`),
	}
}

func insideGitRepo(dir string) bool {
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

func (findTool) Run(ctx context.Context, env core.ToolEnv, raw json.RawMessage) core.ToolResult { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	var a struct {
		Pattern string   `json:"pattern"`
		Path    string   `json:"path"`
		Limit   *float64 `json:"limit"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return core.ErrorResult("Invalid arguments: " + err.Error())
	}
	fd, err := exec.LookPath("fd")
	if err != nil {
		return core.ErrorResult("fd is not installed or not on PATH. Install fd to use find.")
	}
	if a.Path == "" {
		a.Path = "."
	}
	searchPath := tools.ResolvePath(env.Cwd, a.Path)
	if _, err := os.Stat(searchPath); err != nil {
		return core.ErrorResult("Path not found: " + searchPath)
	}
	limit := limitOr(a.Limit, 1000)

	args := []string{"--color=never", "--hidden", "--exclude", ".git"}
	if !insideGitRepo(searchPath) {
		args = append(args, "--no-require-git")
	}
	pattern := a.Pattern
	pathPattern := strings.Contains(pattern, "/")
	if pathPattern && !strings.HasPrefix(pattern, "/") && !strings.HasPrefix(pattern, "**/") && pattern != "**" {
		pattern = "**/" + pattern
	}
	args = append(args, "--glob", "--max-results", strconv.Itoa(limit+1))
	if pathPattern {
		args = append(args, "--full-path")
	}
	args = append(args, "--", pattern, searchPath)

	cmd := exec.CommandContext(ctx, fd, args...) // #nosec G204 -- invokes fd located on PATH without a shell
	var stderr strings.Builder
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return core.ErrorResult("Failed to run fd: " + err.Error())
	}
	if err := cmd.Start(); err != nil {
		return core.ErrorResult("Failed to run fd: " + err.Error())
	}

	var stored []string
	count, outBytes := 0, 0
	limitReached := false
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(strings.TrimSuffix(sc.Text(), "\r"))
		if line == "" {
			continue
		}
		if count == limit {
			limitReached = true
			continue
		}
		res := line
		if filepath.IsAbs(line) {
			base := searchPath
			if env.Cwd != "" {
				if rel, err := filepath.Rel(env.Cwd, line); err == nil && !strings.HasPrefix(rel, "..") {
					base = env.Cwd
				}
			}
			if rel, err := filepath.Rel(base, line); err == nil {
				res = filepath.ToSlash(rel)
				if strings.HasSuffix(line, "/") && !strings.HasSuffix(res, "/") {
					res += "/"
				}
			}
		}
		count++
		if outBytes-1 <= truncate.MaxBytes {
			stored = append(stored, res)
		}
		outBytes += len(res) + 1
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return core.ErrorResult("Operation aborted")
	}
	if waitErr != nil && count == 0 {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = waitErr.Error()
		}
		return core.ErrorResult(msg)
	}
	if count == 0 {
		return core.TextResult("No files found matching pattern")
	}

	tr := truncate.Head(strings.Join(stored, "\n"), math.MaxInt, truncate.MaxBytes)
	out := tr.Text
	var notices []string
	if limitReached {
		notices = append(notices, fmt.Sprintf("%d results limit reached. Use limit=%d for more, or refine pattern", limit, limit*2))
	}
	if tr.Truncated {
		notices = append(notices, truncate.FormatSize(truncate.MaxBytes)+" limit reached")
	}
	if len(notices) > 0 {
		out += "\n\n[" + strings.Join(notices, ". ") + "]"
	}
	return core.TextResult(out)
}
