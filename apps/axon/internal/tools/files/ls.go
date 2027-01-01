package files

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tools"
	"github.com/cheetahbyte/axon/internal/tools/truncate"
)

type lsTool struct{}

func (lsTool) Spec() core.ToolSpec {
	return core.ToolSpec{
		Name:        "ls",
		Description: "List directory contents. Returns entries sorted alphabetically, with '/' suffix for directories. Includes dotfiles. Output is truncated to 500 entries or 50KB (whichever is hit first).",
		Schema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "path": {"type": "string", "description": "Directory to list (default: current directory)"},
    "limit": {"type": "number", "description": "Maximum number of entries to return (default: 500)"}
  }
}`),
	}
}

func (lsTool) Run(_ context.Context, env core.ToolEnv, raw json.RawMessage) core.ToolResult { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	var a struct {
		Path  string   `json:"path"`
		Limit *float64 `json:"limit"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return core.ErrorResult("Invalid arguments: " + err.Error())
	}
	if a.Path == "" {
		a.Path = "."
	}
	dir := tools.ResolvePath(env.Cwd, a.Path)
	limit := limitOr(a.Limit, 500)
	info, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return core.ErrorResult("Path not found: " + dir)
	}
	if err != nil {
		return core.ErrorResult("Cannot read directory: " + err.Error())
	}
	if !info.IsDir() {
		return core.ErrorResult("Not a directory: " + dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return core.ErrorResult("Cannot read directory: " + err.Error())
	}
	sort.Slice(entries, func(i, j int) bool {
		x, y := entries[i].Name(), entries[j].Name()
		lx, ly := strings.ToLower(x), strings.ToLower(y)
		if lx != ly {
			return lx < ly
		}
		return x < y
	})
	var results []string
	limitReached := false
	for _, e := range entries {
		if len(results) >= limit {
			limitReached = true
			break
		}
		name := e.Name()
		if e.IsDir() {
			name += "/"
		} else if e.Type()&os.ModeSymlink != 0 {
			st, err := os.Stat(filepath.Join(dir, e.Name()))
			if err != nil {
				continue
			}
			if st.IsDir() {
				name += "/"
			}
		}
		results = append(results, name)
	}
	if len(results) == 0 {
		return core.TextResult("(empty directory)")
	}
	tr := truncate.Head(strings.Join(results, "\n"), math.MaxInt, truncate.MaxBytes)
	out := tr.Text
	var notices []string
	if limitReached {
		notices = append(notices, fmt.Sprintf("%d entries limit reached. Use limit=%d for more", limit, limit*2))
	}
	if tr.Truncated {
		notices = append(notices, truncate.FormatSize(truncate.MaxBytes)+" limit reached")
	}
	if len(notices) > 0 {
		out += "\n\n[" + strings.Join(notices, ". ") + "]"
	}
	return core.TextResult(out)
}
