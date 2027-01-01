package check

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/cheetahbyte/axon/internal/prompt"
)

// Command is a check command declared in an instruction file.
type Command struct {
	Text, File string
	Global     bool
}

// FindCheck returns the check named by the instruction file closest to cwd.
// Global instruction files come first in prompt.InstructionFiles, so any
// project file with a Check: line wins over them.
func FindCheck(root, cwd string) (Command, bool) {
	files := prompt.InstructionFiles(root, cwd)
	global, shared := "", ""
	if root != "" {
		global = filepath.Join(root, "AGENTS.md")
		if home, err := os.UserHomeDir(); err == nil {
			shared = filepath.Join(home, ".agents", "AGENTS.md")
		}
	}
	for i := len(files) - 1; i >= 0; i-- {
		data, err := os.ReadFile(files[i])
		if err != nil {
			continue
		}
		if text, ok := Line(string(data)); ok {
			return Command{Text: text, File: files[i], Global: files[i] == global || files[i] == shared}, true
		}
	}
	return Command{}, false
}

// Line returns the first code span of the first line outside fenced
// code blocks that starts with "Check:" once a list marker and emphasis are
// removed; the emphasis may close before or after the colon.
func Line(src string) (string, bool) {
	var fence string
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
		after, ok := cutCheck(stripListMarker(trimmed))
		if !ok {
			continue
		}
		if span, ok := codeSpan(after); ok {
			return span, true
		}
	}
	return "", false
}

func fenceOpen(line string) string {
	for _, c := range []byte{'`', '~'} {
		n := 0
		for n < len(line) && line[n] == c {
			n++
		}
		if n >= 3 {
			if c == '`' && strings.Contains(line[n:], "`") {
				return ""
			}
			return line[:n]
		}
	}
	return ""
}

func stripListMarker(line string) string {
	if len(line) >= 2 && strings.ContainsRune("-*+", rune(line[0])) && line[1] == ' ' {
		return strings.TrimSpace(line[2:])
	}
	n := 0
	for n < len(line) && line[n] >= '0' && line[n] <= '9' {
		n++
	}
	if n > 0 && n+1 < len(line) && line[n] == '.' && line[n+1] == ' ' {
		return strings.TrimSpace(line[n+2:])
	}
	return line
}

func cutCheck(line string) (string, bool) {
	for _, mark := range []string{"**", "__", ""} {
		body, ok := strings.CutPrefix(line, mark+"Check")
		if !ok {
			continue
		}
		if rest, ok := strings.CutPrefix(body, ":"); ok {
			return rest, true
		}
		if mark != "" {
			return strings.CutPrefix(body, mark+":")
		}
	}
	return "", false
}

func codeSpan(s string) (string, bool) {
	span, _, ok := cutCodeSpan(s)
	return span, ok
}

func cutCodeSpan(s string) (span, rest string, ok bool) {
	start := strings.IndexByte(s, '`')
	if start < 0 {
		return "", "", false
	}
	n := 0
	for start+n < len(s) && s[start+n] == '`' {
		n++
	}
	ticks := s[start : start+n]
	body := s[start+n:]
	for i := 0; i < len(body); {
		j := strings.Index(body[i:], ticks)
		if j < 0 {
			return "", "", false
		}
		end := i + j
		if end+n < len(body) && body[end+n] == '`' {
			k := end + n
			for k < len(body) && body[k] == '`' {
				k++
			}
			i = k
			continue
		}
		text := strings.TrimSpace(body[:end])
		return text, body[end+n:], text != ""
	}
	return "", "", false
}
