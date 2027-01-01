package check

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	KindPasses  = "passes"
	KindFails   = "fails"
	KindCapture = "capture"
)

// PlanStep is an examined step and its command or artifact path.
type PlanStep struct{ Plan, Task, Text, Kind, Arg string }

// stepKind recognises a run step ("Run", optional spaces, then a code span
// holding the command; fails when the text after the span contains
// "Expected: fails") or a capture step ("Capture" as a whole word, followed by
// a space; its first code span is the path, as in "Capture `x`" or "Capture the
// view to `x`"). "Runner `x`" and "Captured `x`" are not steps.
func stepKind(text string) (kind, arg string, ok bool) {
	if rest, found := strings.CutPrefix(text, "Run"); found {
		arg, after, ok := leadingCodeSpan(strings.TrimLeft(rest, " \t"))
		if !ok {
			return "", "", false
		}
		kind = KindPasses
		if strings.Contains(after, "Expected: fails") {
			kind = KindFails
		}
		return kind, arg, true
	}
	if rest, found := strings.CutPrefix(text, "Capture"); found {
		if rest == "" || (rest[0] != ' ' && rest[0] != '\t') {
			return "", "", false
		}
		if arg, _, ok := cutCodeSpan(rest); ok && arg != "" {
			return KindCapture, arg, true
		}
	}
	return "", "", false
}

// leadingCodeSpan is cutCodeSpan for a code span that starts s and is not empty.
func leadingCodeSpan(s string) (span, rest string, ok bool) {
	if !strings.HasPrefix(s, "`") {
		return "", "", false
	}
	span, rest, ok = cutCodeSpan(s)
	if !ok || span == "" {
		return "", "", false
	}
	return span, rest, true
}

// capturePattern reports whether a capture path is a glob (*, ?, [) or brace
// ({a,b} or {1..3}) expression rather than one literal path. Capture steps name
// a single file, so such a path cannot be checked.
func capturePattern(arg string) bool {
	if strings.ContainsAny(arg, "*?[") {
		return true
	}
	for rest := arg; ; {
		openAt := strings.IndexByte(rest, '{')
		if openAt < 0 {
			return false
		}
		rest = rest[openAt+1:]
		closeAt := strings.IndexByte(rest, '}')
		if closeAt < 0 {
			return false
		}
		if body := rest[:closeAt]; strings.Contains(body, ",") || strings.Contains(body, "..") {
			return true
		}
		rest = rest[closeAt+1:]
	}
}

// ExaminedSteps lists newly ticked recognized steps in changed sections.
func ExaminedSteps(before, after Boxes) []PlanStep {
	var result []PlanStep
	plans := make([]string, 0, len(after))
	for plan := range after {
		plans = append(plans, plan)
	}
	sort.Strings(plans)
	for _, plan := range plans {
		sections := after[plan]
		headings := make([]string, 0, len(sections))
		for h := range sections {
			headings = append(headings, h)
		}
		sort.Strings(headings)
		for _, heading := range headings {
			items := sections[heading]
			if !boxChanged(before[plan][heading], items) {
				continue
			}
			old := map[string]int{}
			now := map[string]int{}
			for _, s := range before[plan][heading] {
				if s.Checked {
					old[s.Text]++
				}
			}
			for _, s := range items {
				if s.Checked {
					now[s.Text]++
				}
			}
			emitted := map[string]bool{}
			for _, s := range items {
				if !s.Checked || emitted[s.Text] || now[s.Text] <= old[s.Text] || blocked(s.Text) {
					continue
				}
				k, a, ok := stepKind(s.Text)
				if ok {
					result = append(result, PlanStep{Plan: plan, Task: heading, Text: s.Text, Kind: k, Arg: a})
					emitted[s.Text] = true
				}
			}
		}
	}
	return result
}

// Step is a plan checkbox and its label.
type Step struct {
	Text    string
	Checked bool
}

// Boxes maps a plan file, relative to the repository top, to its "### Task"
// headings and their checkbox steps.
type Boxes map[string]map[string][]Step

// ReadBoxes reads task checkboxes from Markdown plans under docs/plans.
func ReadBoxes(repoTop string) Boxes {
	boxes := Boxes{}
	if repoTop == "" {
		return boxes
	}
	dir := filepath.Join(repoTop, "docs", "plans")
	root, err := os.OpenRoot(dir)
	if err != nil {
		return boxes
	}
	defer func() { _ = root.Close() }()
	_ = fs.WalkDir(root.FS(), ".", func(relPath string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(relPath) != ".md" {
			return nil
		}
		data, err := root.ReadFile(relPath)
		if err != nil {
			return nil
		}
		if sections := parseSteps(string(data)); len(sections) > 0 {
			boxes[filepath.ToSlash(filepath.Join("docs", "plans", filepath.FromSlash(relPath)))] = sections
		}
		return nil
	})
	return boxes
}

func parseSteps(src string) map[string][]Step { //nolint:gocognit // single-pass parser/transform shares cursor state across branches; extracting helpers would add indirection
	sections := map[string][]Step{}
	var heading, fence string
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
				heading = ""
				if level == 3 && strings.HasPrefix(trimmed, "### Task") {
					heading = strings.TrimSpace(trimmed[4:])
				}
			}
			continue
		}
		if heading == "" {
			continue
		}
		if step, ok := parseStep(trimmed); ok {
			sections[heading] = append(sections[heading], step)
		}
	}
	return sections
}

func parseStep(line string) (Step, bool) {
	if len(line) < 6 || !strings.ContainsRune("-*+", rune(line[0])) || line[1] != ' ' || line[2] != '[' || line[4] != ']' {
		return Step{}, false
	}
	var checked bool
	switch line[3] {
	case ' ':
	case 'x', 'X':
		checked = true
	default:
		return Step{}, false
	}
	return Step{Text: strings.TrimSpace(line[5:]), Checked: checked}, true
}

// OpenSteps lists, for each section in which a box changed, the steps that
// are neither checked nor marked "Blocked:" with a reason. A box changed when the multiset
// of checked step texts differs, so a plan written during the work with only
// open boxes is not reported.
func OpenSteps(before, after Boxes) map[string][]string {
	open := map[string][]string{}
	for plan, sections := range after {
		for heading, steps := range sections {
			if !boxChanged(before[plan][heading], steps) {
				continue
			}
			var list []string
			for _, s := range steps {
				if !s.Checked && !blocked(s.Text) {
					list = append(list, s.Text)
				}
			}
			if len(list) > 0 {
				open[plan+" · "+heading] = list
			}
		}
	}
	return open
}

func blocked(text string) bool {
	for {
		i := strings.Index(text, "Blocked:")
		if i < 0 {
			return false
		}
		text = text[i+len("Blocked:"):]
		if strings.TrimLeft(text, " \t*_") != "" {
			return true
		}
	}
}

func boxChanged(before, after []Step) bool {
	a, b := checkedTexts(before), checkedTexts(after)
	if len(a) != len(b) {
		return true
	}
	for i := range a {
		if a[i] != b[i] {
			return true
		}
	}
	return false
}

func checkedTexts(steps []Step) []string {
	var texts []string
	for _, s := range steps {
		if s.Checked {
			texts = append(texts, s.Text)
		}
	}
	sort.Strings(texts)
	return texts
}
