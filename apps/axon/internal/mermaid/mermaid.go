// Package mermaid adapts mermaid-ascii to width-bounded terminal rows.
// Rendering runs in a disposable copy of the executable: upstream can print
// diagnostics to stdout, panic, and spend unbounded time laying out a graph.
package mermaid

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime/debug"
	"strings"
	"time"
	"unicode"

	"github.com/AlexanderGrooff/mermaid-ascii/pkg/diagram"
	"github.com/AlexanderGrooff/mermaid-ascii/pkg/render"
	"github.com/rivo/uniseg"
)

const (
	helperArg     = "--internal-render-mermaid"
	maxSource     = 64 << 10
	maxLines      = 2000
	maxCells      = 200000
	maxOutput     = 2 << 20
	renderTimeout = time.Second
)

// Render draws source in at most width cells per row. A failed, oversized,
// or unsupported drawing returns false so the caller can show the source.
func Render(source string, width int) ([]string, bool) {
	if !validInput(source, width) {
		return nil, false
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), renderTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, helperArg) // #nosec G204 -- re-executes current binary with fixed helper flag
	cmd.WaitDelay = 100 * time.Millisecond
	input, _ := json.Marshal(request{Source: source, Width: width})
	cmd.Stdin = bytes.NewReader(input)
	var output limitedBuffer
	cmd.Stdout = &output
	if err := cmd.Run(); err != nil {
		return nil, false
	}
	var text string
	dec := json.NewDecoder(bytes.NewReader(output.buf.Bytes()))
	if err := dec.Decode(&text); err != nil {
		return nil, false
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, false
	}
	return rows(text, width)
}

type request struct {
	Source string
	Width  int
}

// RunHelper handles the private renderer invocation, exiting when it matches.
// Call it before normal command dispatch, including in test executables that
// exercise Markdown rendering. Ordinary invocations do nothing.
func RunHelper() {
	if len(os.Args) != 2 || os.Args[1] != helperArg {
		return
	}
	// These are soft heap and stack safeguards, not a hard memory sandbox.
	debug.SetMemoryLimit(32 << 20)
	debug.SetMaxStack(1 << 20)
	if err := helper(os.Stdin, os.Stdout); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func helper(in io.Reader, out io.Writer) error {
	var req request
	if err := json.NewDecoder(io.LimitReader(in, 2*maxSource)).Decode(&req); err != nil {
		return err
	}
	if !validInput(req.Source, req.Width) {
		return errors.New("invalid mermaid input")
	}
	cfg := diagram.DefaultConfig()
	cfg.MaxWidth = req.Width
	text, err := render.RenderDiagram(req.Source, cfg)
	if err != nil {
		return err
	}
	// The library's CLI style can contain classDef SGR colors. Axon owns
	// terminal styling; all other control characters cause source fallback.
	text = sgr.ReplaceAllString(text, "")
	if _, ok := rows(text, req.Width); !ok {
		return errors.New("mermaid output exceeds terminal bounds")
	}
	return json.NewEncoder(out).Encode(text)
}

var sgr = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func validInput(source string, width int) bool {
	if width < 8 || width > maxCells || len(source) == 0 || len(source) > maxSource || strings.Count(source, "\n") >= maxLines {
		return false
	}
	for _, r := range source {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return false
		}
	}
	return true
}

func rows(text string, width int) ([]string, bool) {
	if len(text) == 0 || len(text) > maxOutput {
		return nil, false
	}
	out := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(out) > maxLines {
		return nil, false
	}
	cells := 0
	for i, line := range out {
		out[i] = strings.TrimRight(line, " ")
		for _, r := range out[i] {
			if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
				return nil, false
			}
		}
		w := uniseg.StringWidth(out[i])
		if w > width {
			return nil, false
		}
		cells += w
		if cells > maxCells {
			return nil, false
		}
	}
	if cells == 0 {
		return nil, false
	}
	return out, true
}

type limitedBuffer struct{ buf bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if len(p) > maxOutput-b.buf.Len() {
		return 0, errors.New("mermaid output limit exceeded")
	}
	return b.buf.Write(p)
}
