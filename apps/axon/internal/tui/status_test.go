package tui

import (
	"strings"
	"testing"
)

func TestStatusLineIsDimUnlessColored(t *testing.T) {
	got := StatusLine([]Segment{
		{Name: "git", Text: "main", Icon: "I", Note: "+1 ~2"},
		{Name: "gap", Text: " "},
		{Name: "context", Text: "91%", Color: ColorRed},
		{Name: "plain", Text: "2 subagents"},
	}, 80)
	sep := styleDim + " · " + styleReset
	want := styleDim + "I main +1 ~2" + styleReset + sep +
		"\x1b[31m91%" + styleReset + sep + styleDim + "2 subagents" + styleReset
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if strings.Contains(got, "•") {
		t.Errorf("heavy separator in %q", got)
	}
}

func TestStatusLineFitsByDisplayWidth(t *testing.T) {
	segs := []Segment{
		{Text: "~/Developer/axon", Path: true, Left: true},
		{Text: "main", Note: "+1 ~2", Left: true},
		{Text: "1%", Long: "1% of 500k"},
		{Text: "日本語"},
	}
	for w := 1; w <= 80; w++ {
		line := StatusLine(segs, w)
		if got := displayWidth(line); got > w {
			t.Errorf("width %d: line is %d cells: %q", w, got, line)
		}
	}
}

func TestStatusLineEscapesControlText(t *testing.T) {
	got := StatusLine([]Segment{{Text: "a\x1b[2Jb", Color: ColorYellow}}, 80)
	if strings.Contains(got, "\x1b[2J") {
		t.Errorf("control sequence reached the line: %q", got)
	}
}

func TestStatusLineCountsNerdFontIconsAsOneCell(t *testing.T) {
	for _, icon := range []string{"\U000f062c", "\uf2f2", "\ue0a0", "\U000f029a", "\U000f140b", "\U000ffffd"} {
		if got := displayWidth(icon); got != 1 {
			t.Errorf("%U counts %d cells, want 1", []rune(icon)[0], got)
		}
	}
	line := plain(StatusLine([]Segment{{Text: "main", Icon: "\U000f062c"}, {Text: "$0.000"}}, 80))
	if line != "\U000f062c main · $0.000" {
		t.Errorf("an icon must be followed by a space: %q", line)
	}
}

func footerSegs() []Segment {
	return []Segment{
		{Name: "cwd", Text: "~/Developer/axon", Path: true, Left: true},
		{Name: "git", Text: "main", Note: "+1", Left: true},
		{Name: "context", Text: "1%", Long: "1% of 500k"},
		{Name: "cost", Text: "$0.020"},
		{Name: "elapsed", Text: "5s"},
		{Name: "cache", Text: "cache 0%"},
		{Name: "subagents", Text: "2 subagents"},
		{Name: "background", Text: "1 background"},
		{Name: "mcp", Text: "mcp 0/1"},
	}
}

func TestStatusLineGroupsLeftAndRight(t *testing.T) {
	got := plain(StatusLine(footerSegs(), 120))
	if displayWidth(got) != 120 {
		t.Fatalf("the groups do not span the row: %d cells %q", displayWidth(got), got)
	}
	if !strings.HasPrefix(got, "~/Developer/axon · main +1  ") || !strings.HasSuffix(got, "  1% of 500k · $0.020 · 5s · cache 0% · 2 subagents · 1 background · mcp 0/1") {
		t.Errorf("got %q", got)
	}
}

func TestStatusLineShowsLongFormOnlyWithRoom(t *testing.T) {
	segs := footerSegs()[:4]
	left := displayWidth("~/Developer/axon · main +1")
	short := "1% · $0.020"
	long := "1% of 500k · $0.020"
	if got := plain(StatusLine(segs, left+3+displayWidth(long))); !strings.HasSuffix(got, long) {
		t.Errorf("room for the long form: %q", got)
	}
	if got := plain(StatusLine(segs, left+3+displayWidth(long)-1)); !strings.HasSuffix(got, short) || strings.Contains(got, "of 500k") {
		t.Errorf("no room for the long form: %q", got)
	}
	if got := plain(StatusLine(segs, left+3+displayWidth(short)-1)); !strings.HasSuffix(got, "1%") || strings.Contains(got, "$0.020") || strings.Contains(got, "of 500k") {
		t.Errorf("the cost gives way before the long form is tried: %q", got)
	}
}

func TestStatusLineDropOrderAtNarrowWidths(t *testing.T) {
	cases := []struct {
		w    int
		want string
	}{
		{120, "~/Developer/axon · main +1  1% of 500k · $0.020 · 5s · cache 0% · 2 subagents · 1 background · mcp 0/1"},
		{100, "~/Developer/axon · main +1  1% · $0.020 · 5s · cache 0% · 2 subagents · 1 background · mcp 0/1"},
		{90, "~/Developer/axon · main +1  1% · $0.020 · 5s · 2 subagents · 1 background · mcp 0/1"},
		{80, "~/Developer/axon · main +1  1% · $0.020 · 5s · 2 subagents · 1 background"},
		{70, "~/Developer/axon · main +1  1% · $0.020 · 5s · 1 background"},
		{50, "~/Developer/axon · main +1  1% · $0.020 · 5s"},
		{42, "~/Developer/axon · main +1  1% · $0.020"},
		{35, "~/Developer/axon · main +1  1%"},
		{28, "~/Developer/axon · main +1"},
		{25, "~/Developer/axon"},
		{15, "…/axon"},
		{5, "…/ax…"},
	}
	for _, c := range cases {
		got := plain(StatusLine(footerSegs(), c.w))
		if strings.Join(strings.Fields(got), " ") != strings.Join(strings.Fields(c.want), " ") {
			t.Errorf("width %d: got %q, want %q", c.w, got, c.want)
		}
		if displayWidth(got) > c.w {
			t.Errorf("width %d: %d cells", c.w, displayWidth(got))
		}
	}
}

func TestStatusLineKeepsOneListWhenAGroupIsEmpty(t *testing.T) {
	right := []Segment{{Text: "a"}, {Text: "b"}}
	if got := plain(StatusLine(right, 40)); got != "a · b" {
		t.Errorf("got %q", got)
	}
	left := []Segment{{Text: "~/x", Left: true}, {Text: "main", Left: true}}
	if got := plain(StatusLine(left, 40)); got != "~/x · main" {
		t.Errorf("got %q", got)
	}
	segs := footerSegs()
	segs[1].Text = ""
	if got := plain(StatusLine(segs, 120)); !strings.HasPrefix(got, "~/Developer/axon  ") || !strings.HasSuffix(got, "mcp 0/1") {
		t.Errorf("an empty git segment leaves cwd alone on the left: %q", got)
	}
}

func TestStatusLinePathKeepsIconAndEscapes(t *testing.T) {
	got := plain(StatusLine([]Segment{{Text: "/tmp/a\x1b[2J/b", Icon: "I", Path: true}}, 80))
	if strings.Contains(got, "\x1b") || !strings.HasPrefix(got, "I /tmp/") {
		t.Errorf("got %q", got)
	}
	if got := plain(StatusLine([]Segment{{Text: "~", Path: true}}, 1)); got != "~" {
		t.Errorf("got %q", got)
	}
}

func TestStatusLinePathLosesLeadingComponentsOneByOne(t *testing.T) {
	seg := []Segment{{Text: "~/Dev/code/axon", Path: true}}
	for w, want := range map[int]string{15: "~/Dev/code/axon", 14: "…/code/axon", 11: "…/code/axon", 10: "…/axon", 6: "…/axon", 5: "…/ax…"} {
		if got := plain(StatusLine(seg, w)); got != want {
			t.Errorf("width %d: got %q, want %q", w, got, want)
		}
	}
}
