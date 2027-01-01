package check

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

const planPath = "docs/plans/p.md"

func boxes(sections map[string][]Step) Boxes {
	return Boxes{planPath: sections}
}

func open(text string) Step { return Step{Text: text} }

func done(text string) Step { return Step{Text: text, Checked: true} }

func steps(list ...Step) []Step { return list }

func TestStepKind(t *testing.T) {
	for _, tc := range []struct {
		text, kind, arg string
		ok              bool
	}{
		{"Run `go test ./...`. Expected: passes", "passes", "go test ./...", true},
		{"Run `make x`. Expected: fails with `boom`", "fails", "make x", true},
		{"Run `make x Expected: fails`. Expected: passes", "passes", "make x Expected: fails", true},
		{"Run`make`. Expected: passes", "passes", "make", true},
		{"Run ``go test -run `X` ./...``. Expected: passes", "passes", "go test -run `X` ./...", true},
		{"Capture `docs/evidence/v.txt`. Expected: it shows x", "capture", "docs/evidence/v.txt", true},
		{"Capture\t`docs/evidence/v.txt` of the view to `other.txt`", "capture", "docs/evidence/v.txt", true},
		{"Capture `docs/evidence/*.txt`", "capture", "docs/evidence/*.txt", true},
		{"Capture the view to `docs/evidence/v.txt`. Expected: it shows x", "capture", "docs/evidence/v.txt", true},
		{"Capture the views to `docs/evidence/{a,b}.txt`", "capture", "docs/evidence/{a,b}.txt", true},
		{"Capture the view", "", "", false},
		{"Captures to `docs/evidence/v.txt`", "", "", false},
		{"Captured `docs/evidence/v.txt`", "", "", false},
		{"Capture`docs/evidence/v.txt`", "", "", false},
		{"Capture ``", "", "", false},
		{"Capture `docs/evidence/v.txt", "", "", false},
		{"Runner `x`", "", "", false},
		{"Run the suite with `x`", "", "", false},
		{"Write the test", "", "", false}, {"Running `x`", "", "", false},
	} {
		k, a, ok := stepKind(tc.text)
		if k != tc.kind || a != tc.arg || ok != tc.ok {
			t.Errorf("%q: %q %q %v", tc.text, k, a, ok)
		}
	}
}

func TestCapturePattern(t *testing.T) {
	for arg, want := range map[string]bool{
		"docs/evidence/v.txt":         false,
		"docs/evidence/{v}.txt":       false,
		"docs/evidence/v{.txt":        false,
		"docs/evidence/*.txt":         true,
		"docs/evidence/v?.txt":        true,
		"docs/evidence/v[12].txt":     true,
		"docs/evidence/{a,b}.txt":     true,
		"docs/evidence/v{1..3}.txt":   true,
		"docs/evidence/{x}/{a,b}.txt": true,
	} {
		if got := capturePattern(arg); got != want {
			t.Errorf("capturePattern(%q) = %v; want %v", arg, got, want)
		}
	}
}

func TestPatternCaptureIsExamined(t *testing.T) {
	text := "Capture `docs/evidence/{a,b}.txt`. Expected: both views"
	got := ExaminedSteps(nil, boxes(map[string][]Step{"Task": steps(done(text))}))
	want := []PlanStep{{Plan: planPath, Task: "Task", Text: text, Kind: KindCapture, Arg: "docs/evidence/{a,b}.txt"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v; want %+v", got, want)
	}
}

func TestStepTickedAtBaselineIsNotExamined(t *testing.T) {
	text := "Run `a`. Expected: passes"
	before := boxes(map[string][]Step{"Task": steps(done(text), open("b"))})
	after := boxes(map[string][]Step{"Task": steps(done(text), done("b"))})
	if got := ExaminedSteps(before, after); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
	after = boxes(map[string][]Step{"Task": steps(done(text), done(text))})
	if got := ExaminedSteps(before, after); len(got) != 1 || got[0].Text != text {
		t.Fatalf("got %+v", got)
	}
}
func TestRewordedStepIsExamined(t *testing.T) {
	before := boxes(map[string][]Step{"Task": steps(done("Run `a`. Expected: passes"))})
	text := "Run `a` now. Expected: passes"
	after := boxes(map[string][]Step{"Task": steps(done(text))})
	if got := ExaminedSteps(before, after); len(got) != 1 || got[0].Text != text {
		t.Fatalf("got %+v", got)
	}
}
func TestOtherAndBlockedStepsAreNotExamined(t *testing.T) {
	after := boxes(map[string][]Step{"Task": steps(done("Write the test"), done("Run `a`. Expected: passes Blocked: no device"))})
	if got := ExaminedSteps(nil, after); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestOpenSteps(t *testing.T) {
	const task1, task2 = "Task 1: one", "Task 2: two"
	key := planPath + " · " + task1
	tests := []struct {
		name          string
		before, after Boxes
		want          map[string][]string
	}{
		{
			name:   "ticked one",
			before: boxes(map[string][]Step{task1: steps(open("a"), open("b"))}),
			after:  boxes(map[string][]Step{task1: steps(done("a"), open("b"))}),
			want:   map[string][]string{key: {"b"}},
		},
		{
			name:   "blocked",
			before: boxes(map[string][]Step{task1: steps(open("a"), open("b"))}),
			after:  boxes(map[string][]Step{task1: steps(done("a"), open("b Blocked: no device"))}),
			want:   map[string][]string{},
		},
		{
			name:   "blocked without reason",
			before: boxes(map[string][]Step{task1: steps(open("a"), open("b"), open("c"))}),
			after:  boxes(map[string][]Step{task1: steps(done("a"), open("b Blocked:"), open("c **Blocked:**"))}),
			want:   map[string][]string{key: {"b Blocked:", "c **Blocked:**"}},
		},
		{
			name:   "bold blocked with reason",
			before: boxes(map[string][]Step{task1: steps(open("a"), open("b"))}),
			after:  boxes(map[string][]Step{task1: steps(done("a"), open("b **Blocked:** needs a device"))}),
			want:   map[string][]string{},
		},
		{
			name: "untouched section",
			before: boxes(map[string][]Step{
				task1: steps(open("a"), open("b")),
				task2: steps(open("c")),
			}),
			after: boxes(map[string][]Step{
				task1: steps(done("a"), done("b")),
				task2: steps(open("c")),
			}),
			want: map[string][]string{},
		},
		{
			name:   "added step",
			before: boxes(map[string][]Step{task1: steps(open("a"))}),
			after:  boxes(map[string][]Step{task1: steps(done("a"), open("new"))}),
			want:   map[string][]string{key: {"new"}},
		},
		{
			name:   "removed step",
			before: boxes(map[string][]Step{task1: steps(open("a"), open("gone"))}),
			after:  boxes(map[string][]Step{task1: steps(done("a"))}),
			want:   map[string][]string{},
		},
		{
			name:   "new plan with open boxes",
			before: Boxes{},
			after:  boxes(map[string][]Step{task1: steps(open("a"), open("b"))}),
			want:   map[string][]string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := OpenSteps(tt.before, tt.after); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("OpenSteps = %v; want %v", got, tt.want)
			}
		})
	}
}

func TestReadBoxes(t *testing.T) {
	top := t.TempDir()
	t.Setenv("AXON_HOME", filepath.Join(top, "home"))
	dir := filepath.Join(top, "docs", "plans", "old")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	src := "# Plan\n\n- [ ] not in a task\n\n### Task 1: one\n\n- [x] a\n- [ ] b\n\n```\n- [ ] fenced\n```\n\n## Deviations\n\n- [ ] after\n"
	if err := os.WriteFile(filepath.Join(dir, "p.md"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	want := Boxes{"docs/plans/old/p.md": {"Task 1: one": steps(done("a"), open("b"))}}
	if got := ReadBoxes(top); !reflect.DeepEqual(got, want) {
		t.Fatalf("ReadBoxes = %v; want %v", got, want)
	}
}
