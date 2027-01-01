package tui

import (
	"fmt"
	"strings"
	"testing"
)

func TestFindCompleteToken(t *testing.T) {
	cases := []struct {
		text  string
		cur   int
		want  CompleteToken
		found bool
	}{
		{"/", 1, CompleteToken{0, 1, "/", true}, true},
		{"/mo", 3, CompleteToken{0, 3, "/mo", true}, true},
		{"/mo", 2, CompleteToken{0, 3, "/m", true}, true},
		{"/mo", 0, CompleteToken{}, false},
		{"/model ", 7, CompleteToken{}, false},
		{"/model arg", 10, CompleteToken{}, false},
		{"/model arg", 6, CompleteToken{0, 6, "/model", true}, true},
		{"/a\nb", 4, CompleteToken{}, false},
		{"hello", 5, CompleteToken{}, false},
		{"see /usr/bin", 12, CompleteToken{}, false},
		{"see /skill:re", 13, CompleteToken{4, 13, "/skill:re", false}, true},
		{"see /Skill:re", 13, CompleteToken{4, 13, "/Skill:re", false}, true},
		{"see /skill:re and more", 13, CompleteToken{4, 13, "/skill:re", false}, true},
		{"see /skill:re and more", 11, CompleteToken{}, false},
		{"see /skill:re", 12, CompleteToken{}, false},
		{"see\n/skill:", 11, CompleteToken{4, 11, "/skill:", false}, true},
		{"日本 /skill:x", len("日本 /skill:x"), CompleteToken{len("日本 "), len("日本 /skill:x"), "/skill:x", false}, true},
		{"x/skill:re", 10, CompleteToken{}, false},
		{"see /skill", 10, CompleteToken{4, 10, "/skill", false}, true},
		{"/skill:a /skill:b", 17, CompleteToken{9, 17, "/skill:b", false}, true},
		{"/skill:a /skill:b", 8, CompleteToken{0, 8, "/skill:a", true}, true},
		{"/skill:issue and /", 18, CompleteToken{17, 18, "/", false}, true},
		{"/skill:issue and /iss", 21, CompleteToken{17, 21, "/iss", false}, true},
		{"/skill:issue and /iss more", 21, CompleteToken{17, 21, "/iss", false}, true},
		{"/skill:issue and /iss more", 20, CompleteToken{}, false},
		{"hello /", 7, CompleteToken{6, 7, "/", false}, true},
		{"hello /u", 8, CompleteToken{6, 8, "/u", false}, true},
		{"see /usr/", 9, CompleteToken{}, false},
		{"see /usr/bin", 12, CompleteToken{}, false},
		{"see /tmp/x", 10, CompleteToken{}, false},
		{"see /usr/bin now", 12, CompleteToken{}, false},
		{"and/or", 6, CompleteToken{}, false},
		{"and /or/", 8, CompleteToken{}, false},
		{"a/b", 3, CompleteToken{}, false},
		{"see a/", 6, CompleteToken{}, false},
		{"see https://example.com", 23, CompleteToken{}, false},
		{"see https:/", 11, CompleteToken{}, false},
		{"see //", 6, CompleteToken{}, false},
		{"see `run /", 10, CompleteToken{9, 10, "/", false}, true},
		{"see `x` /", 9, CompleteToken{8, 9, "/", false}, true},
		{"see `x /y` /", 12, CompleteToken{11, 12, "/", false}, true},
		{"see `x /y` z", 9, CompleteToken{}, false},
		{"```\nfoo /", 9, CompleteToken{}, false},
		{"```\nfoo\n```\nbar /", 17, CompleteToken{16, 17, "/", false}, true},
		{"first line\nsecond /", 19, CompleteToken{18, 19, "/", false}, true},
		{"first /a\nsecond", 8, CompleteToken{6, 8, "/a", false}, true},
		{"日本語 /", len("日本語 /"), CompleteToken{len("日本語 "), len("日本語 /"), "/", false}, true},
		{"日本語/", len("日本語/"), CompleteToken{}, false},
		{"a\t/s", 4, CompleteToken{2, 4, "/s", false}, true},
	}
	for _, c := range cases {
		got, ok := FindCompleteToken(c.text, c.cur)
		if ok != c.found || (ok && got != c.want) {
			t.Errorf("%q at %d: got %+v %v, want %+v %v", c.text, c.cur, got, ok, c.want, c.found)
		}
	}
}

func TestApplyCompletion(t *testing.T) {
	cases := []struct {
		text, insert string
		tok          CompleteToken
		args         bool
		want         string
		cur          int
	}{
		{"/mo", "/model", CompleteToken{0, 3, "/mo", true}, false, "/model", 6},
		{"/co", "/compact", CompleteToken{0, 3, "/co", true}, true, "/compact ", 9},
		{"/co rest", "/compact", CompleteToken{0, 3, "/co", true}, true, "/compact rest", 9},
		{"/co\nsecond line", "/compact", CompleteToken{0, 3, "/co", true}, true, "/compact \nsecond line", 9},
		{"a\n日本 /sk and", "/skill:review", CompleteToken{len("a\n日本 "), len("a\n日本 /sk"), "/sk", false}, true, "a\n日本 /skill:review and", len("a\n日本 /skill:review ")},
		{"日本語 /skill:r", "/skill:review", CompleteToken{len("日本語 "), len("日本語 /skill:r"), "/skill:r", false}, true, "日本語 /skill:review ", len("日本語 /skill:review ")},
	}
	for _, c := range cases {
		got, cur := ApplyCompletion(c.text, c.tok, c.insert, c.args)
		if got != c.want || cur != c.cur {
			t.Errorf("%q: got %q cursor %d, want %q cursor %d", c.text, got, cur, c.want, c.cur)
		}
	}
}

func TestApplyCompletionMidMessage(t *testing.T) {
	text := "/skill:issue and /"
	tok, ok := FindCompleteToken(text, len(text))
	if !ok {
		t.Fatal("no token")
	}
	got, cur := ApplyCompletion(text, tok, "/skill:review", true)
	if got != "/skill:issue and /skill:review " || cur != len(got) {
		t.Errorf("got %q cursor %d", got, cur)
	}
	text = "日本 /re and more"
	tok, _ = FindCompleteToken(text, len("日本 /re"))
	got, cur = ApplyCompletion(text, tok, "/skill:review", true)
	if got != "日本 /skill:review and more" || cur != len("日本 /skill:review ") {
		t.Errorf("got %q cursor %d", got, cur)
	}
}

func TestMenuMatchesSkillAlias(t *testing.T) {
	items := []Item{
		{Label: "/skill:tissue", Alias: "tissue", Value: "/skill:tissue"},
		{Label: "/skill:issue", Alias: "issue", Value: "/skill:issue"},
		{Label: "/skill:deploy", Alias: "deploy", Value: "/skill:deploy"},
	}
	p := NewMenu(items)
	for filter, want := range map[string]string{
		"/":          "/skill:tissue /skill:issue /skill:deploy",
		"/sk":        "/skill:tissue /skill:issue /skill:deploy",
		"/iss":       "/skill:issue /skill:tissue",
		"/skill:iss": "/skill:issue",
		"/skill:":    "/skill:tissue /skill:issue /skill:deploy",
		"/dep":       "/skill:deploy",
		"/skill:zzz": "",
	} {
		p.SetFilter(filter)
		if got := strings.Join(menuLabels(p), " "); got != want {
			t.Errorf("%q: got %q, want %q", filter, got, want)
		}
	}
}

func menuItems() []Item {
	return []Item{
		{Label: "/model", Detail: "Pick a model", Value: "/model"},
		{Label: "/resume", Detail: "Resume", Value: "/resume"},
		{Label: "/review", Detail: "template", Value: "/review", Args: true},
		{Label: "/skill:review", Detail: "skill", Value: "/skill:review", Args: true},
		{Label: "/skill:deploy", Detail: "skill", Value: "/skill:deploy", Args: true},
		{Label: "/Xylo", Detail: "x", Value: "/Xylo"},
	}
}

func menuLabels(p *Picker) []string {
	var out []string
	for _, m := range p.matches {
		out = append(out, p.items[m].Label)
	}
	return out
}

func TestMenuOrdersPrefixMatchesFirst(t *testing.T) {
	p := NewMenu(menuItems())
	p.SetFilter("/re")
	if got := strings.Join(menuLabels(p), " "); got != "/resume /review /skill:review" {
		t.Errorf("/re: %s", got)
	}
	p.SetFilter("/RE")
	if got := strings.Join(menuLabels(p), " "); got != "/resume /review /skill:review" {
		t.Errorf("/RE: %s", got)
	}
	p.SetFilter("/sk")
	if got := strings.Join(menuLabels(p), " "); got != "/skill:review /skill:deploy" {
		t.Errorf("/sk: %s", got)
	}
	p.SetFilter("/skill:re")
	if got := strings.Join(menuLabels(p), " "); got != "/skill:review" {
		t.Errorf("/skill:re: %s", got)
	}
	p.SetFilter("/")
	if len(p.matches) != len(menuItems()) {
		t.Errorf("/: %d matches", len(p.matches))
	}
	p.SetFilter("/zzz")
	if len(p.matches) != 0 {
		t.Errorf("/zzz: %v", menuLabels(p))
	}
	p.SetFilter("/xyl")
	if got := strings.Join(menuLabels(p), " "); got != "/Xylo" {
		t.Errorf("/prefix: %s", got)
	}
}

func TestMenuContainingMatchesFollowPrefixMatches(t *testing.T) {
	p := NewMenu([]Item{{Label: "/zz-view"}, {Label: "/view"}, {Label: "/a-view"}, {Label: "/vie"}})
	p.SetFilter("/vi")
	if got := strings.Join(menuLabels(p), " "); got != "/view /vie /zz-view /a-view" {
		t.Errorf("got %s", got)
	}
}

func TestMenuSelection(t *testing.T) {
	p := NewMenu(menuItems())
	p.SetFilter("/")
	p.Move(-1)
	if it, _ := p.Selected(); it.Label != "/model" {
		t.Errorf("selection left the top: %s", it.Label)
	}
	p.Move(2)
	if it, _ := p.Selected(); it.Label != "/review" {
		t.Errorf("got %s", it.Label)
	}
	p.Move(100)
	if it, _ := p.Selected(); it.Label != "/Xylo" {
		t.Errorf("got %s", it.Label)
	}
	p.SetFilter("/zzz")
	if _, ok := p.Selected(); ok {
		t.Error("nothing should be selected without matches")
	}
}

func bigMenu(n int) *Picker {
	var items []Item
	for i := 0; i < n; i++ {
		items = append(items, Item{Label: fmt.Sprintf("/cmd%02d", i), Detail: "d " + strings.Repeat("日", 30), Value: "x"})
	}
	p := NewMenu(items)
	p.SetFilter("/")
	return p
}

var wantSelect = StyleAccent + panelMarker

func panelBody(row string) string {
	b := borderChar(borderSide)
	return strings.TrimSuffix(strings.TrimPrefix(row, b), b)
}

func TestMenuRenderShowsTenEntriesWithoutCounter(t *testing.T) {
	p := bigMenu(14)
	rows := plainAll(p.RenderMenu(60, 20))
	if len(rows) != 10 {
		t.Fatalf("rows %q", rows)
	}
	for _, r := range rows {
		if strings.Contains(r, "/14") || displayWidth(r) != 60 {
			t.Errorf("counter or ragged row %q", r)
		}
	}
	if !strings.HasPrefix(plain(rows[1]), "│   /cmd01") || !strings.HasPrefix(plain(rows[0]), "│ ❯ /cmd00") || !strings.HasSuffix(plain(rows[0]), "│") {
		t.Errorf("marker on the selection, side borders on every row: %q", plainAll(rows[:2]))
	}
	if rows := bigMenu(10).RenderMenu(60, 20); len(rows) != 10 || strings.ContainsAny(plain(strings.Join(rows, "")), "↑↓") {
		t.Errorf("ten entries show no marker: %q", plainAll(rows))
	}
}

func TestMenuRenderScrollsWithSelectionAndMarksMore(t *testing.T) {
	p := bigMenu(14)
	rows := plainAll(p.RenderMenu(60, 20))
	if !strings.Contains(rows[9], "↓") || strings.Contains(rows[0], "↑") {
		t.Errorf("down marker on the last row only: %q", rows)
	}
	p.Move(11)
	rows = plainAll(p.RenderMenu(60, 20))
	if !strings.Contains(rows[0], "↑") || strings.Contains(strings.Join(rows[1:], ""), "↑") {
		t.Errorf("up marker on the first row: %q", rows)
	}
	sel := -1
	for i, r := range rows {
		if strings.HasPrefix(r, "│ ❯ /cmd11") {
			sel = i
		}
	}
	if sel < 0 {
		t.Errorf("the selection scrolled out of view: %q", rows)
	}
	p.Move(5)
	rows = plainAll(p.RenderMenu(60, 20))
	if strings.Contains(strings.Join(rows, ""), "↓") || !strings.Contains(rows[0], "↑") {
		t.Errorf("at the end only the up marker: %q", rows)
	}
}

func TestMenuRenderRoomLimits(t *testing.T) {
	p := bigMenu(14)
	p.Move(11)
	for _, room := range []int{1, 3, 7} {
		rows := plainAll(p.RenderMenu(60, room))
		if len(rows) != room {
			t.Fatalf("room %d: %d rows", room, len(rows))
		}
		found := false
		for _, r := range rows {
			found = found || strings.HasPrefix(r, "│ ❯ /cmd11")
		}
		if !found {
			t.Errorf("room %d: selection not visible: %q", room, rows)
		}
	}
	if rows := p.RenderMenu(60, 0); len(rows) != 0 {
		t.Errorf("room 0: %d rows", len(rows))
	}
	if rows := p.RenderMenu(60, 1); !strings.Contains(plain(rows[0]), "↓") {
		t.Errorf("a single row with entries beyond it marks them: %q", plain(rows[0]))
	}
}

func TestMenuRenderColumnsAndTruncation(t *testing.T) {
	p := NewMenu([]Item{
		{Label: "/a", Detail: "short"},
		{Label: "/longer-name", Detail: "日本語日本語日本語日本語日本語日本語日本語日本語"},
	})
	p.SetFilter("/")
	rows := plainAll(p.RenderMenu(40, 5))
	if !strings.HasPrefix(rows[0], "│ ❯ /a"+spaces(10+3)+"short") {
		t.Errorf("descriptions start 3 cells after the widest name: %q", rows)
	}
	if !strings.HasPrefix(rows[1], "│   /longer-name   日本語") {
		t.Errorf("row %q", rows[1])
	}
	for _, r := range rows {
		if displayWidth(r) != 40 {
			t.Errorf("row %q is %d cells", r, displayWidth(r))
		}
	}
	if !strings.Contains(rows[1], "…") || strings.Contains(rows[1], "日本語日本語日本語日本語日本語日本語日本語日本語") {
		t.Errorf("the description is cut with an ellipsis: %q", rows[1])
	}
	i0 := strings.Index(rows[0], "short")
	i1 := strings.Index(rows[1], "日")
	if i0 < 0 || i1 < 0 {
		t.Fatalf("labels missing: %q", rows)
	}
	if displayWidth(rows[0][:i0]) != displayWidth(rows[1][:i1]) {
		t.Errorf("columns are not aligned: %q", rows)
	}
}

func TestMenuRenderStylesSelectionWithoutBackground(t *testing.T) {
	rows := bigMenu(3).RenderMenu(60, 5)
	sel := panelBody(rows[0])
	if !strings.HasPrefix(sel, " "+wantSelect+StyleFgOff+" ") {
		t.Errorf("the selected row has the marker in the accent in the gutter: %q", rows[0])
	}
	if !strings.Contains(sel, StyleAccent+styleBold+"/cmd00") || !strings.Contains(sel, StyleFgOff+spaces(menuGap)+StyleFgOff+"d ") {
		t.Errorf("selected name is bold accent, description normal: %q", rows[0])
	}
	if strings.Contains(sel, styleDim) {
		t.Errorf("no dim on the selected row: %q", rows[0])
	}
	if got := plain(rows[0]); !strings.HasPrefix(got, "│ ❯ /cmd00") || !strings.HasPrefix(plain(rows[1]), "│   /cmd01") {
		t.Errorf("the marker sits under the prompt of the box: %q %q", got, plain(rows[1]))
	}
	for _, r := range rows {
		if !strings.HasPrefix(r, borderChar(borderSide)) || !strings.HasSuffix(r, borderChar(borderSide)) {
			t.Errorf("a dim border on each side: %q", r)
		}
	}
	for _, r := range rows[1:] {
		body := panelBody(r)
		if strings.Contains(body, wantSelect) || strings.Contains(body, StyleAccent) {
			t.Errorf("no accent: %q", r)
		}
		if !strings.Contains(body, styleDim+"d ") {
			t.Errorf("dim description: %q", r)
		}
		if !strings.HasSuffix(body, styleReset) {
			t.Errorf("the body must reset before the border: %q", r)
		}
	}
}

func TestMenuRenderHasNoBackground(t *testing.T) {
	rows := bigMenu(3).RenderMenu(60, 5)
	for _, r := range rows {
		if strings.Contains(r, "\x1b[48") || strings.Contains(r, "\x1b[4") {
			t.Errorf("no background on any row: %q", r)
		}
	}
	for _, r := range rows[1:] {
		if !strings.Contains(plain(r), "/cmd") {
			t.Errorf("row %q", r)
		}
	}
}

func TestMenuRenderNeverExceedsWidth(t *testing.T) {
	p := bigMenu(14)
	for w := 1; w <= 80; w++ {
		for _, r := range p.RenderMenu(w, 12) {
			if displayWidth(r) > w {
				t.Fatalf("width %d: row %q is %d cells", w, r, displayWidth(r))
			}
		}
	}
}

func TestEditorCursorAndSetTextAt(t *testing.T) {
	e := NewEditor(nil)
	e.Handle(Key{Paste: "日本 ab"})
	if e.Cursor() != len("日本 ab") {
		t.Errorf("cursor %d", e.Cursor())
	}
	e.SetTextAt("/compact rest", 8)
	e.Handle(Key{Rune: 'x'})
	if e.Text() != "/compactx rest" {
		t.Errorf("got %q", e.Text())
	}
}

func menuFrame(w, h int, start bool, menu *Picker) frame {
	tr := NewTranscript(100, 1<<20)
	for i := 0; i < 40; i++ {
		tr.Append("line")
	}
	var panel Panel
	if menu != nil {
		panel = menu
	}
	return composeFrame(frameInput{
		w: w, h: h, tr: tr, start: start, header: StartHeader(w, "dev", false),
		box: box(1), boxRow: 1, menu: panel, status: "S",
	})
}

func TestSessionFrameMenuSitsDirectlyAboveBoxAndTakesViewportRows(t *testing.T) {
	closed := menuFrame(100, 30, false, nil)
	open := menuFrame(100, 30, false, bigMenu(14))
	if open.viewH != closed.viewH-11 || open.curRow != closed.curRow {
		t.Errorf("viewport %d -> %d, cursor %d -> %d", closed.viewH, open.viewH, closed.curRow, open.curRow)
	}
	rows := screenText(open.rows)
	ta := rowIndex(rows, "Ta")
	if !strings.HasPrefix(rows[ta-12], "  ╭") || !strings.HasPrefix(rows[ta-11], "  │ ❯ /cmd00") || !strings.HasPrefix(rows[ta-2], "  │   /cmd09") {
		t.Errorf("the panel is not framed above the box: %q", rows[ta-13:ta+1])
	}
	if !strings.HasPrefix(rows[ta-1], "  ├") || !strings.HasSuffix(rows[ta-1], "┤") || strings.Contains(rows[ta-12], "/cmd") {
		t.Errorf("the box's top edge is the separator under the panel: %q", rows[ta-1])
	}
	top := open.curRow
	if open.rows[top] != closed.rows[top] || open.rows[top+1] != closed.rows[top+1] || open.rows[top-1] == closed.rows[top-1] || open.rows[top-2] == closed.rows[top-2] {
		t.Errorf("the box text and bottom edge must not move, the panel must sit above it")
	}
}

func TestStartFrameMenuOverlaysRowsAboveBoxAndKeepsEverythingElse(t *testing.T) {
	closed := menuFrame(120, 60, true, nil)
	open := menuFrame(120, 60, true, bigMenu(14))
	if closed.curRow != open.curRow || len(closed.rows) != len(open.rows) {
		t.Fatalf("the menu moved the box: %d -> %d", closed.curRow, open.curRow)
	}
	first := closed.curRow - 2
	for i := range open.rows {
		switch {
		case i >= first-10 && i <= first+1:
			if open.rows[i] == closed.rows[i] {
				t.Errorf("row %d not overlaid", i)
			}
		case open.rows[i] != closed.rows[i]:
			t.Errorf("row %d changed: %q -> %q", i, closed.rows[i], open.rows[i])
		}
	}
	text := screenText(open.rows)
	bw := BoxWidth(120, true)
	left := (120 - bw) / 2
	row := plain(strings.ReplaceAll(open.rows[first], eraseLine, ""))
	if displayWidth(row) != left+bw || !strings.HasPrefix(row, spaces(left)) || strings.TrimSpace(text[first]) == "" {
		t.Errorf("panel is not aligned with the box: %q", row)
	}
	reopened := menuFrame(120, 60, true, nil)
	for i := range reopened.rows {
		if reopened.rows[i] != closed.rows[i] {
			t.Errorf("closing does not restore row %d", i)
		}
	}
}

func TestStartFrameMenuShortWindowShowsWhatFits(t *testing.T) {
	for _, h := range []int{9, 10, 12, 16, 20} {
		closed := menuFrame(100, h, true, nil)
		open := menuFrame(100, h, true, bigMenu(14))
		if closed.curRow != open.curRow {
			t.Errorf("h %d: box moved %d -> %d", h, closed.curRow, open.curRow)
		}
		changed := 0
		for i := range open.rows {
			if open.rows[i] != closed.rows[i] {
				changed++
			}
		}
		if changed < 1 || changed > 12 {
			t.Errorf("h %d: %d rows overlaid", h, changed)
		}
	}
}

func TestSessionFrameMenuShortWindowKeepsViewportRow(t *testing.T) {
	for _, h := range []int{8, 10, 14} {
		f := menuFrame(100, h, false, bigMenu(14))
		if closed := menuFrame(100, h, false, nil); f.viewH < min(minViewport, closed.viewH) || f.viewH < 1 && closed.viewH >= 1 {
			t.Errorf("h %d: viewport %d", h, f.viewH)
		}
	}
}

func TestFrameRowsNeverExceedWidthWithMenu(t *testing.T) {
	for _, w := range []int{20, 40, 59, 60, 100, 165} {
		for _, h := range []int{8, 14, 20, 30} {
			for _, start := range []bool{false, true} {
				f := menuFrame(w, h, start, bigMenu(14))
				if len(f.rows) != h {
					t.Errorf("%dx%d start %v: %d rows", w, h, start, len(f.rows))
				}
				for _, r := range f.rows {
					if displayWidth(strings.ReplaceAll(r, eraseLine, "")) > w {
						t.Errorf("%dx%d start %v: row %q is %d cells", w, h, start, r, displayWidth(r))
					}
				}
			}
		}
	}
}

func TestFindCDToken(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	cases := []struct {
		text  string
		cur   int
		want  CompleteToken
		found bool
	}{
		{"/cd ax", 6, CompleteToken{4, 6, "ax", false}, true},
		{"/cd   ax", 8, CompleteToken{4, 8, "ax", false}, true},
		{"/cd\t\tax", 7, CompleteToken{4, 7, "ax", false}, true},
		{"/cd \t ax", 8, CompleteToken{4, 8, "ax", false}, true},
		{"/cd ./ax", 8, CompleteToken{4, 8, "./ax", false}, true},
		{"/cd ../ax", 9, CompleteToken{4, 9, "../ax", false}, true},
		{"/cd /some/root/ax", 17, CompleteToken{4, 17, "/some/root/ax", false}, true},
		{"/cd ~/My Projects/ax", 20, CompleteToken{4, 20, "~/My Projects/ax", false}, true},
		{"/cd @ax", 7, CompleteToken{4, 7, "@ax", false}, true},
		{"/cd ax", 0, CompleteToken{}, false},
		{"/cd ax", 2, CompleteToken{}, false},
		{"/cd ax", 3, CompleteToken{}, false},
		{"/cd ax", 4, CompleteToken{}, false},
		{"/cd ax", 5, CompleteToken{}, false},
		{"/cd", 3, CompleteToken{}, false},
		{"/cd ", 4, CompleteToken{}, false},
		{"/cd   ", 6, CompleteToken{}, false},
		{"/cd ax/", 7, CompleteToken{}, false},
		{"/cd /", 5, CompleteToken{}, false},
		{"/cd .", 5, CompleteToken{}, false},
		{"/cd ..", 6, CompleteToken{}, false},
		{"/cd ~", 5, CompleteToken{}, false},
		{"/cd ~/", 6, CompleteToken{}, false},
		{"/cd a/.", 7, CompleteToken{}, false},
		{"/cd a/..", 8, CompleteToken{}, false},
		{"/cd My Project", 14, CompleteToken{}, false},
		{"/cd ~/My Projects/a b", 21, CompleteToken{}, false},
		{"/cd ax ", 7, CompleteToken{}, false},
		{"/cd ax\t", 7, CompleteToken{}, false},
		{"/cd ax\nmore", 11, CompleteToken{}, false},
		{"/cd\nax", 6, CompleteToken{}, false},
		{"/cd ax\r", 7, CompleteToken{}, false},
		{"/cdx ax", 7, CompleteToken{}, false},
		{"/cd/ax", 6, CompleteToken{}, false},
		{"/CD ax", 6, CompleteToken{}, false},
		{" /cd ax", 7, CompleteToken{}, false},
		{"see /cd ax", 10, CompleteToken{}, false},
	}
	for _, c := range cases {
		got, ok := FindCDToken(c.text, c.cur)
		if ok != c.found || (ok && got != c.want) {
			t.Errorf("%q at %d: got %+v %v, want %+v %v", c.text, c.cur, got, ok, c.want, c.found)
		}
	}
}

func TestCDCompletionReplacesTheWholeArgument(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	cases := []struct {
		text, insert, want string
	}{
		{"/cd ax", "/tmp/axon", "/cd /tmp/axon"},
		{"/cd   ax", "/tmp/axon", "/cd /tmp/axon"},
		{"/cd\t\tax", "/tmp/axon", "/cd\t/tmp/axon"},
		{"/cd ~/My Projects/ax", "/Users/me/My Projects/axon", "/cd /Users/me/My Projects/axon"},
		{"/cd  ../ax", "/Users/me/Developer/axon docs", "/cd /Users/me/Developer/axon docs"},
	}
	for _, c := range cases {
		tok, ok := FindCDToken(c.text, len(c.text))
		if !ok {
			t.Fatalf("%q: no token", c.text)
		}
		got, cur := ApplyCompletion(c.text, tok, c.insert, false)
		if got != c.want || cur != len(got) {
			t.Errorf("%q: got %q at %d, want %q at %d", c.text, got, cur, c.want, len(c.want))
		}
	}
}
