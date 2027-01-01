package tui

import (
	"strings"
	"testing"
)

func TestFindAtToken(t *testing.T) {
	cases := []struct {
		text  string
		cur   int
		want  CompleteToken
		found bool
	}{
		{"@", 1, CompleteToken{0, 1, "", false}, true},
		{"@inter", 6, CompleteToken{0, 6, "inter", false}, true},
		{"@inter", 3, CompleteToken{}, false},
		{"@inter", 0, CompleteToken{}, false},
		{"see @tui/fra", 12, CompleteToken{4, 12, "tui/fra", false}, true},
		{"see @a and more", 6, CompleteToken{4, 6, "a", false}, true},
		{"see @a and more", 5, CompleteToken{}, false},
		{"see @a ", 7, CompleteToken{}, false},
		{"mail me@host", 12, CompleteToken{}, false},
		{"foo@1.2", 7, CompleteToken{}, false},
		{"a@", 2, CompleteToken{}, false},
		{"hello", 5, CompleteToken{}, false},
		{"line one\n@x", 11, CompleteToken{9, 11, "x", false}, true},
		{"line one\nmore @", 15, CompleteToken{14, 15, "", false}, true},
		{"a\t@b", 4, CompleteToken{2, 4, "b", false}, true},
		{"@a@b", 4, CompleteToken{0, 4, "a@b", false}, true},
		{"日本語 @fi", len("日本語 @fi"), CompleteToken{len("日本語 "), len("日本語 @fi"), "fi", false}, true},
		{"日本@fi", len("日本@fi"), CompleteToken{}, false},
		{`@"my fi`, len(`@"my fi`), CompleteToken{0, len(`@"my fi`), "my fi", false}, true},
		{`see @"`, len(`see @"`), CompleteToken{4, 6, "", false}, true},
		{`@"my file.txt" `, len(`@"my file.txt" `), CompleteToken{}, false},
		{`@"my file.txt"`, len(`@"my file.txt"`), CompleteToken{}, false},
		{`@"a b" @c`, len(`@"a b" @c`), CompleteToken{7, 9, "c", false}, true},
		{`x@"a b`, len(`x@"a b`), CompleteToken{}, false},
		{"@\"a\n@b", len("@\"a\n@b"), CompleteToken{4, 6, "b", false}, true},
	}
	for _, c := range cases {
		got, ok := FindAtToken(c.text, c.cur)
		if ok != c.found || (ok && got != c.want) {
			t.Errorf("%q at %d: got %+v %v, want %+v %v", c.text, c.cur, got, ok, c.want, c.found)
		}
	}
}

func TestAtCompletionReplacement(t *testing.T) {
	cases := []struct {
		text, path string
		cur        int
		want       string
	}{
		{"@int", "cmd/axon/interactive.go", 4, "@cmd/axon/interactive.go "},
		{"look at @int now", "a/b.go", 12, "look at @a/b.go now"},
		{"look at @int", "a b/c.go", 12, `look at @"a b/c.go" `},
		{"x\n@", "m.go", 3, "x\n@m.go "},
	}
	for _, c := range cases {
		tok, ok := FindAtToken(c.text, c.cur)
		if !ok {
			t.Fatalf("%q: no token", c.text)
		}
		got, cur := ApplyCompletion(c.text, tok, AtValue(c.path), true)
		if got != c.want {
			t.Errorf("%q: got %q, want %q", c.text, got, c.want)
		}
		if got[:cur] != strings.TrimSuffix(c.want, strings.TrimPrefix(c.want, got[:cur])) {
			t.Errorf("%q: cursor %d", c.text, cur)
		}
	}
}

func TestScanAtRefs(t *testing.T) {
	text := `fix @a/b.go and @"c d.txt", mail x@y.z @ @"open and @e`
	var got []string
	for _, r := range ScanAtRefs(text) {
		got = append(got, text[r.Start:r.End]+"|"+r.Path)
	}
	want := []string{"@a/b.go|a/b.go", `@"c d.txt"|c d.txt`, "@e|e"}
	if strings.Join(got, ";") != strings.Join(want, ";") {
		t.Errorf("got %q, want %q", got, want)
	}
	many := strings.Repeat("@x ", 30)
	if n := len(ScanAtRefs(many)); n != maxAtRefs {
		t.Errorf("%d refs, want %d", n, maxAtRefs)
	}
}

func TestMarkAtRefs(t *testing.T) {
	exists := func(p string) bool { return p == "a.go" || p == "c d.txt" }
	got := MarkAtRefs(`see @a.go, @a.go. @missing @"c d.txt" x`, exists)
	want := "see " + StyleAccent + "@a.go" + StyleFgOff + ", " + StyleAccent + "@a.go" + StyleFgOff + ". @missing " +
		StyleAccent + `@"c d.txt"` + StyleFgOff + " x"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if got := MarkAtRefs("no refs", exists); got != "no refs" {
		t.Errorf("got %q", got)
	}
}

func TestUserBlockRefsAccent(t *testing.T) {
	rows := UserBlockRefs("open @a.go now", nil, 40, testShade, func(p string) bool { return p == "a.go" })
	if !strings.Contains(strings.Join(rows, ""), StyleAccent+"@a.go") {
		t.Errorf("reference not in accent: %q", rows)
	}
	for _, r := range rows {
		if displayWidth(r) > 40 {
			t.Errorf("row %q is %d cells", r, displayWidth(r))
		}
	}
	plainRows := UserBlockRefs("open @a.go now", nil, 40, testShade, nil)
	if strings.Contains(strings.Join(plainRows, ""), StyleAccent+"@a.go") {
		t.Errorf("nil exists marks nothing: %q", plainRows)
	}
}

func TestShortenPath(t *testing.T) {
	cases := []struct {
		path  string
		width int
		want  string
	}{
		{"a/b.go", 10, "a/b.go"},
		{"internal/tui/frame.go", 30, "internal/tui/frame.go"},
		{"internal/tui/frame.go", 16, "…/tui/frame.go"},
		{"internal/tui/frame.go", 13, "…/frame.go"},
		{"internal/tui/frame.go", 8, "…rame.go"},
		{"cmd/日本語日本語.go", 9, "…本語.go"},
		{"verylongname.go", 6, "…me.go"},
		{"x", 1, "x"},
	}
	for _, c := range cases {
		got := ShortenPath(c.path, c.width)
		if got != c.want {
			t.Errorf("%q at %d: got %q, want %q", c.path, c.width, got, c.want)
		}
		if displayWidth(got) > c.width {
			t.Errorf("%q at %d: %d cells", c.path, c.width, displayWidth(got))
		}
	}
}

func TestFileMenuRender(t *testing.T) {
	p := NewFileMenu([]Item{
		{Label: "internal/tui/frame.go", Value: "@internal/tui/frame.go"},
		{Label: "README.md"},
		{Label: strings.Repeat("deep/", 20) + "file.go"},
	})
	rows := p.RenderMenu(40, 10)
	if len(rows) != 3 {
		t.Fatalf("%d rows", len(rows))
	}
	if !strings.Contains(rows[0], "internal/tui/"+StyleAccent+styleBold+"frame.go") || strings.Contains(rows[0], styleDim+"internal") {
		t.Errorf("selected row: directory plain, name bold accent: %q", rows[0])
	}
	if !strings.Contains(rows[1], "README.md") || strings.Contains(rows[1], styleDim+"README") {
		t.Errorf("a bare name is not dim: %q", rows[1])
	}
	if !strings.Contains(plain(rows[2]), "file.go") || !strings.Contains(plain(rows[2]), "…/") {
		t.Errorf("a long path keeps its name: %q", plain(rows[2]))
	}
	p.Move(2)
	if sel, _ := p.Selected(); sel.Label != p.items[2].Label {
		t.Errorf("selection %q", sel.Label)
	}
}

func TestFileMenuNoteIsDim(t *testing.T) {
	p := NewFileMenu([]Item{{Label: "Install fsearch or fd", Note: true}})
	rows := p.RenderMenu(50, 5)
	if len(rows) != 1 || strings.Contains(rows[0], wantSelect) || !strings.Contains(rows[0], styleDim+"Install") {
		t.Errorf("note row: %q", rows)
	}
}

func TestFileMenuWidthInvariant(t *testing.T) {
	var items []Item
	for i := 0; i < 14; i++ {
		items = append(items, Item{Label: strings.Repeat("日本/", i) + "名前.go"})
	}
	for _, w := range []int{10, 30, 59, 60, 100} {
		for _, start := range []bool{false, true} {
			p := NewFileMenu(items)
			p.Move(5)
			in := frameInput{
				w: w, h: 20, tr: NewTranscript(100, 1<<20), start: start, header: StartHeader(w, "dev", false),
				box: []string{"pad", "@x", "blank", "info", "pad"}, boxRow: 1,
				menu: p,
			}
			for _, r := range composeFrame(in).rows {
				if displayWidth(strings.ReplaceAll(r, eraseLine, "")) > w {
					t.Errorf("width %d start %v: row %q is %d cells", w, start, r, displayWidth(r))
				}
			}
		}
	}
}

func TestShortenPathKeepsDirectoryName(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	cases := []struct {
		path  string
		width int
		want  string
	}{
		{"/Users/me/Developer/axon/", 30, "/Users/me/Developer/axon/"},
		{"/Users/me/Developer/axon/", 17, "…/Developer/axon/"},
		{"/Users/me/Developer/axon/", 16, "…/axon/"},
		{"/Users/me/Developer/axon/", 7, "…/axon/"},
		{"/Users/me/Developer/axon/", 6, "…axon/"},
		{"/Users/me/Developer/axon/", 5, "…xon/"},
		{"/a/verylongdirectory/", 8, "…ectory/"},
		{"axon/", 3, "…n/"},
		{"/", 1, "/"},
	}
	for _, c := range cases {
		got := ShortenPath(c.path, c.width)
		if got != c.want {
			t.Errorf("%q at %d: got %q, want %q", c.path, c.width, got, c.want)
		}
		if displayWidth(got) > c.width {
			t.Errorf("%q at %d: %d cells", c.path, c.width, displayWidth(got))
		}
	}
}

func TestFileMenuDirectoryRowsAccentTheName(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	p := NewFileMenu([]Item{
		{Label: "/Users/me/Developer/axon/", Value: "/Users/me/Developer/axon"},
		{Label: "/Users/me/Projects/other/", Value: "/Users/me/Projects/other"},
	})
	for _, w := range []int{60, 16} {
		rows := p.RenderMenu(w, 10)
		if len(rows) != 2 {
			t.Fatalf("width %d: %d rows", w, len(rows))
		}
		if !strings.Contains(rows[0], StyleAccent+styleBold+"axon/"+styleBoldOff) || !strings.Contains(plain(rows[0]), "axon/") {
			t.Errorf("width %d: selected row accents the name and its slash: %q", w, rows[0])
		}
		if strings.Contains(rows[1], StyleAccent+styleBold) || !strings.Contains(plain(rows[1]), "other/") || !strings.Contains(rows[1], styleDim) {
			t.Errorf("width %d: other row keeps its name plain after a dim directory: %q", w, rows[1])
		}
		for _, r := range rows {
			if displayWidth(r) > w {
				t.Errorf("width %d: row %q is %d cells", w, r, displayWidth(r))
			}
		}
	}
}
