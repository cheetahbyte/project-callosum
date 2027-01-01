package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

func TestBulletRowsIndentsAfterTheFirstRow(t *testing.T) {
	got, used := bulletRows([]string{"one", "two", "", "three"}, false)
	m := tui.BodyMark
	want := []string{"⏺ " + m + "one", "  " + m + "two", "", "  " + m + "three"}
	if strings.Join(got, "|") != strings.Join(want, "|") || !used {
		t.Errorf("got %q, used %v", got, used)
	}
	got, _ = bulletRows([]string{"", "next"}, false)
	if got[0] != "" || got[1] != "⏺ "+tui.BodyMark+"next" {
		t.Errorf("a blank row does not take the bullet: %q", got)
	}
	got, _ = bulletRows([]string{"more"}, true)
	if got[0] != "  "+tui.BodyMark+"more" {
		t.Errorf("a reply that has its bullet continues indented: %q", got)
	}
}

func TestShortToolCallingTextIsNarration(t *testing.T) {
	m := &core.Message{Blocks: []core.Block{{Type: core.BlockText}, {Type: core.BlockToolCall}}}
	if !isNarration(m, 8) {
		t.Error("an eight-row message with a tool call is narration")
	}
	if isNarration(&core.Message{Blocks: []core.Block{{Type: core.BlockText}}}, 8) {
		t.Error("text without tool calls is an answer")
	}
	if isNarration(m, 9) {
		t.Error("a nine-row message is an answer even if it calls a tool")
	}
}

func TestNarrationWrapsUnderTheDimMarker(t *testing.T) {
	rows := narrationRows([]string{"one two three", "", "four"}, 13)
	if got := strings.Join(plain(rows), "|"); got != "· one two|  three||  four" {
		t.Fatalf("got %q", got)
	}
	for _, r := range rows {
		if r != "" && !strings.HasPrefix(r, tui.StyleDim) {
			t.Errorf("narration must be dim: %q", r)
		}
	}
}

func TestThinkingRowsMarkFirstRowOnly(t *testing.T) {
	a := &attachUI{width: 30}
	rows := thinkingRowsAt(strings.Repeat("word ", 12), false, a.inner())
	if len(rows) < 2 {
		t.Fatalf("want a wrapped line: %q", rows)
	}
	got := plain(rows)
	if !strings.HasPrefix(got[0], "✻ ") || !strings.HasPrefix(got[1], "  ") || strings.Contains(got[1], "✻") {
		t.Errorf("mark on the first row, indent after: %q", got)
	}
	for _, r := range rows {
		if !strings.HasPrefix(r, tui.StyleDim+tui.StyleItalic) || tui.TextWidth(r) > a.inner() {
			t.Errorf("row is dim italic and fits: %q", r)
		}
	}
	if next := thinkingRowsAt("again", true, a.inner()); plain(next)[0] != "  again" {
		t.Errorf("a later line is indented: %q", next)
	}
	if blank := thinkingRowsAt("  ", false, a.inner()); len(blank) != 1 || blank[0] != "" {
		t.Errorf("a blank line stays empty: %q", blank)
	}
}

func toolEvent(kind core.EventKind, id, name, args, parent string, failed bool) core.Event {
	e := core.Event{Kind: kind, Call: &core.Block{CallID: id, Name: name, Args: json.RawMessage(args)}, Parent: parent}
	if kind == core.EvToolEnd {
		e.Message = &core.Message{Role: core.RoleTool, CallID: id, IsError: failed, Blocks: []core.Block{{Type: core.BlockText, Text: "out"}}}
	}
	return e
}

func TestRunningCallsStayInTheLiveRegionUntilTheirResult(t *testing.T) {
	u := &attachUI{width: 80, screen: tui.NewScreen(nil), lastBlank: true}
	u.toolStart(toolEvent(core.EvToolStart, "1", "codemode", `{"code":"run()"}`, "", false))
	u.toolStart(toolEvent(core.EvToolStart, "2", "read", `{"path":"a.go"}`, "1", false))
	u.toolStart(toolEvent(core.EvToolStart, "3", "bash", `{"command":"ls"}`, "1", false))
	u.toolStart(toolEvent(core.EvToolStart, "4", "bash", `{"command":"pwd"}`, "", false))
	got := plain(u.liveTools())
	want := []string{"▸ Script(run())", "  ▸ Read(a.go)", "  ▸ Bash(ls)", "", "▸ Bash(pwd)"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("live rows %q, want %q", got, want)
	}
	u.toolEnd(toolEvent(core.EvToolEnd, "3", "bash", `{"command":"ls"}`, "1", true))
	rows := u.headerRows(u.tools[0], callOK, "")
	if !strings.HasPrefix(rows[2], "  "+tui.StyleError+"▸") || !strings.HasPrefix(rows[1], "  "+tui.StyleDim+"▸") {
		t.Errorf("a nested call's bullet follows its own state: %q", rows)
	}
	u.toolEnd(toolEvent(core.EvToolEnd, "1", "codemode", `{"code":"run()"}`, "", false))
	if len(u.tools) != 1 || u.tools[0].call.CallID != "4" {
		t.Errorf("the other call stays running: %d running", len(u.tools))
	}
	q, d := views(u.liveTools())
	if len(q) != 3 || !strings.HasPrefix(q[0], "▸ 1 script") || q[2] != "▸ Bash(pwd)" {
		t.Errorf("quiet live calls %q, want the finished count and running call", q)
	}
	if len(d) != 3 || !strings.HasPrefix(d[0], "▸ Script(run())") || d[2] != "▸ Bash(pwd)" {
		t.Errorf("detailed live calls %q, want both call headers", d)
	}
	u.flushTools()
	if len(u.tools) != 0 {
		t.Error("flush commits what is left")
	}
}
