package lineedit

import (
	"slices"
	"strings"
	"testing"
)

// feed sends each chunk in its own Feed call and returns all events.
func feed(e *Editor, chunks ...string) []Event {
	var events []Event
	for _, c := range chunks {
		events = append(events, e.Feed([]byte(c))...)
	}
	return events
}

func expectEvents(t *testing.T, got []Event, want ...Event) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("events %+v, want %+v", got, want)
	}
}

func expectText(t *testing.T, e *Editor, want string) {
	t.Helper()
	if got := e.Text(); got != want {
		t.Fatalf("buffer %q, want %q", got, want)
	}
}

func TestTypedLineSubmitsOnEnter(t *testing.T) {
	for _, enter := range []string{"\r", "\n"} {
		e := New()
		expectEvents(t, feed(e, "h", "i", " there"))
		expectText(t, e, "hi there")
		expectEvents(t, feed(e, enter), Event{Kind: Submit, Text: "hi there"})
		expectText(t, e, "")
	}
}

func TestBlankBufferSubmitsNothing(t *testing.T) {
	for _, input := range []string{"\r", "\n", "   \r", " \t \n"} {
		e := New()
		expectEvents(t, feed(e, input))
		expectText(t, e, "")
	}
}

func TestBackslashBeforeEnterContinuesTheLine(t *testing.T) {
	e := New()
	expectEvents(t, feed(e, `first \`, "\r", "second", "\r"), Event{Kind: Submit, Text: "first \nsecond"})
}

func TestBackslashNotAtTheEndSubmits(t *testing.T) {
	e := New()
	expectEvents(t, feed(e, `a\b`, "\r"), Event{Kind: Submit, Text: `a\b`})
}

func TestUnbracketedBurstInsertsNewlinesUntilAFinalLineEnd(t *testing.T) {
	e := New()
	expectEvents(t, feed(e, "one\ntwo\r\nthree\rfour"))
	expectText(t, e, "one\ntwo\nthree\nfour")
	expectEvents(t, feed(e, "\r\n"), Event{Kind: Submit, Text: "one\ntwo\nthree\nfour"})
	expectText(t, e, "")
}

func TestBurstEndingInLineEndSubmitsOnce(t *testing.T) {
	e := New()
	expectEvents(t, feed(e, "one\ntwo\n"), Event{Kind: Submit, Text: "one\ntwo"})
	expectEvents(t, feed(e, "x\r\n"), Event{Kind: Submit, Text: "x"})
}

func TestMultiByteCharacterSplitAcrossCallsIsKeptWhole(t *testing.T) {
	e := New()
	expectEvents(t, feed(e, "a\xe2", "\x82", "\xacb\xf0\x9f", "\x99\x82"))
	expectText(t, e, "a€b🙂")
}

func TestInvalidUTF8IsDropped(t *testing.T) {
	e := New()
	expectEvents(t, feed(e, "a\xffb\xe2\x82c\x80d\xc0\xafe"))
	expectText(t, e, "abcde")
}

func TestTruncatedCharacterBeforeOtherInputIsDropped(t *testing.T) {
	e := New()
	expectEvents(t, feed(e, "a\xe2", "b"))
	expectText(t, e, "ab")
}

func TestUnknownControlCharactersAreDropped(t *testing.T) {
	e := New()
	expectEvents(t, feed(e, "a\x00\x07\x0c\x1c\x1fb\xc2\x85c"))
	expectText(t, e, "abc")
}

func TestCtrlCInterruptsAndKeepsTheBuffer(t *testing.T) {
	e := New()
	expectEvents(t, feed(e, "draft\x03"), Event{Kind: Interrupt})
	expectText(t, e, "draft")
	expectEvents(t, feed(e, "\x03"), Event{Kind: Interrupt})
	expectText(t, e, "draft")
}

func TestCtrlDOnEmptyBufferIsEOF(t *testing.T) {
	e := New()
	expectEvents(t, feed(e, "\x04"), Event{Kind: EOF})
}

func TestCtrlDOnNonEmptyBufferDeletesForward(t *testing.T) {
	e := New()
	expectEvents(t, feed(e, "ab€c", "\x1b[D\x1b[D\x04"))
	expectText(t, e, "abc")
	expectEvents(t, feed(e, "\x1b[C\x04"))
	expectText(t, e, "abc")
}

func TestAltEnterAndShiftEnterInsertANewline(t *testing.T) {
	for _, key := range []string{"\x1b\r", "\x1b\n", "\x1b[13;2u"} {
		e := New()
		expectEvents(t, feed(e, "one", key, "two"))
		expectText(t, e, "one\ntwo")
	}
}

func TestAltEnterSplitAcrossCallsDoesNotSubmit(t *testing.T) {
	e := New()
	expectEvents(t, feed(e, "one\x1b", "\r"))
	expectText(t, e, "one\n")
}

func TestUnknownEscapeSequencesAreDroppedWhole(t *testing.T) {
	e := New()
	expectEvents(t, feed(e, "a\x1b[12;5Zb\x1b[?2004hc\x1bOPd\x1bxe\x1b]0;title\x07f\x1b]8;;u\x1b\\g\x1bP1$r\x1b\\h"))
	expectText(t, e, "abcdefgh")
}

func TestEscapeSequenceSplitAcrossCallsIsDroppedWhole(t *testing.T) {
	seq := "\x1b[1;2P"
	for i := 1; i < len(seq); i++ {
		e := New()
		expectEvents(t, feed(e, "a"+seq[:i], seq[i:]+"b"))
		expectText(t, e, "ab")
	}
}

func TestLoneEscapeDoesNothing(t *testing.T) {
	e := New()
	expectEvents(t, feed(e, "ab", "\x1b", "\x1b"))
	expectText(t, e, "ab")
	expectEvents(t, feed(e, "c"))
	expectText(t, e, "abc")
	expectEvents(t, feed(e, "\x1b\x7f"))
	expectText(t, e, "ab")
}

func TestControlCharacterInsideSequenceEndsIt(t *testing.T) {
	e := New()
	expectEvents(t, feed(e, "a\x1b[1\x03"), Event{Kind: Interrupt})
	expectText(t, e, "a")
}

// TestEditingKeys starts each case from typed text with the cursor at
// the end, presses keys, then types "|" to show where the cursor is.
func TestEditingKeys(t *testing.T) {
	cases := []struct {
		name, typed, keys, want string
	}{
		{"left", "abc", "\x1b[D", "ab|c"},
		{"left in application mode", "abc", "\x1bOD", "ab|c"},
		{"ctrl-b", "abc", "\x02\x02", "a|bc"},
		{"left at start stays", "ab", "\x01\x1b[D", "|ab"},
		{"right", "abc", "\x01\x1b[C", "a|bc"},
		{"right in application mode", "abc", "\x01\x1bOC", "a|bc"},
		{"ctrl-f", "abc", "\x01\x06\x06", "ab|c"},
		{"right at end stays", "ab", "\x06", "ab|"},
		{"home", "abc", "\x1b[H", "|abc"},
		{"home in application mode", "abc", "\x1bOH", "|abc"},
		{"home as tilde 1", "abc", "\x1b[1~", "|abc"},
		{"home as tilde 7", "abc", "\x1b[7~", "|abc"},
		{"ctrl-a", "abc", "\x01", "|abc"},
		{"end", "abc", "\x01\x1b[F", "abc|"},
		{"end in application mode", "abc", "\x01\x1bOF", "abc|"},
		{"end as tilde 4", "abc", "\x01\x1b[4~", "abc|"},
		{"end as tilde 8", "abc", "\x01\x1b[8~", "abc|"},
		{"ctrl-e", "abc", "\x01\x05", "abc|"},
		{"home stays on the current line", "one\ntwo", "\x01", "one\n|two"},
		{"end stays on the current line", "one\ntwo", "\x1b[A\x01\x05", "one|\ntwo"},
		{"alt-b", "foo bar-baz  ", "\x1bb", "foo bar-|baz  "},
		{"alt-b twice", "foo bar-baz", "\x1bb\x1bb", "foo |bar-baz"},
		{"ctrl-left", "foo bar", "\x1b[1;5D", "foo |bar"},
		{"alt-left", "foo bar", "\x1b[1;3D", "foo |bar"},
		{"alt-f", "foo bar-baz", "\x01\x1bf", "foo| bar-baz"},
		{"alt-f twice", "foo bar-baz", "\x01\x1bf\x1bf", "foo bar|-baz"},
		{"ctrl-right", "foo bar", "\x01\x1b[1;5C", "foo| bar"},
		{"alt-right", "foo bar", "\x01\x1b[1;3C", "foo| bar"},
		{"word moves over letters of any script", "über straße", "\x1bb", "über |straße"},
		{"backspace", "abc", "\x7f", "ab|"},
		{"ctrl-h", "abc", "\x08", "ab|"},
		{"backspace at start", "abc", "\x01\x7f", "|abc"},
		{"delete", "abc", "\x01\x1b[3~", "|bc"},
		{"delete at end", "abc", "\x1b[3~", "abc|"},
		{"ctrl-k", "abc def", "\x1bb\x0b", "abc |"},
		{"ctrl-k within the current line", "one\ntwo", "\x1b[A\x01\x0b", "|\ntwo"},
		{"ctrl-u", "abc def", "\x1bb\x15", "|def"},
		{"ctrl-u within the current line", "one\ntwo", "\x02\x15", "one\n|o"},
		{"ctrl-w", "foo bar  ", "\x17", "foo |"},
		{"ctrl-w keeps punctuation in the word", "a foo/bar", "\x17", "a |"},
		{"ctrl-w at start", "foo", "\x01\x17", "|foo"},
		{"multi-byte left and backspace", "a€🙂", "\x1b[D\x7f", "a|🙂"},
		{"multi-byte delete", "a€🙂", "\x01\x06\x1b[3~", "a|🙂"},
		{"multi-byte ctrl-w", "x 🙂€", "\x17", "x |"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := New()
			expectEvents(t, feed(e, c.typed, c.keys, "|"))
			expectText(t, e, c.want)
		})
	}
}

const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
)

func TestBracketedPasteInsertsTextAndNeverSubmits(t *testing.T) {
	e := New()
	pasted := "one\r\ntwo\rthree\n\tfour\x03\x04\x7f\x00 \x1b[31mred\x1b[0m \x1bx\x1b]0;t\x07end\r"
	expectEvents(t, feed(e, "> "+pasteStart+pasted+pasteEnd))
	expectText(t, e, "> one\ntwo\nthree\n\tfour red end\n")
	expectEvents(t, feed(e, "!\r"), Event{Kind: Submit, Text: "> one\ntwo\nthree\n\tfour red end\n!"})
}

func TestBracketedPasteEndingInLineEndAtEndOfCallDoesNotSubmit(t *testing.T) {
	e := New()
	expectEvents(t, feed(e, pasteStart+"line\r"+pasteEnd))
	expectText(t, e, "line\n")
	e = New()
	expectEvents(t, feed(e, pasteStart+"line\r", "\n"+pasteEnd))
	expectText(t, e, "line\n")
}

func TestUnterminatedPasteKeepsPasting(t *testing.T) {
	e := New()
	expectEvents(t, feed(e, pasteStart+"one\r", "two\n", "\x03"))
	expectText(t, e, "one\ntwo\n")
	expectEvents(t, feed(e, pasteEnd+"\r"), Event{Kind: Submit, Text: "one\ntwo\n"})
}

func TestBracketedPasteSplitAtEveryOffsetOfItsMarkers(t *testing.T) {
	// Outside a paste, Ctrl-C would interrupt and the CR would submit.
	input := "a" + pasteStart + "b\x03\r" + pasteEnd + "c"
	for _, marker := range []int{1, 1 + len(pasteStart) + 3} {
		for i := marker; i <= marker+len(pasteStart); i++ {
			e := New()
			expectEvents(t, feed(e, input[:i], input[i:]))
			expectText(t, e, "ab\nc")
		}
	}
}

func TestMarkersSplitByteByByte(t *testing.T) {
	e := New()
	input := "a" + pasteStart + "b\r\nc" + pasteEnd + "d"
	var chunks []string
	for i := range len(input) {
		chunks = append(chunks, input[i:i+1])
	}
	expectEvents(t, feed(e, chunks...))
	expectText(t, e, "ab\ncd")
}

const (
	up   = "\x1b[A"
	down = "\x1b[B"
)

func remembered(entries ...string) *Editor {
	e := New()
	for _, s := range entries {
		e.Remember(s)
	}
	return e
}

func TestUpAndDownBrowseHistoryAndKeepTheDraft(t *testing.T) {
	e := remembered("first", "second")
	expectEvents(t, feed(e, "draft", up))
	expectText(t, e, "second")
	expectEvents(t, feed(e, up))
	expectText(t, e, "first")
	expectEvents(t, feed(e, up))
	expectText(t, e, "first")
	expectEvents(t, feed(e, down))
	expectText(t, e, "second")
	expectEvents(t, feed(e, down, "!"))
	expectText(t, e, "draft!")
	expectEvents(t, feed(e, down))
	expectText(t, e, "draft!")
}

func TestCtrlPAndCtrlNBrowseHistory(t *testing.T) {
	e := remembered("first", "second")
	expectEvents(t, feed(e, "\x10\x10"))
	expectText(t, e, "first")
	expectEvents(t, feed(e, "\x0e"))
	expectText(t, e, "second")
}

func TestRecalledEntryHasTheCursorAtTheEnd(t *testing.T) {
	e := remembered("first")
	expectEvents(t, feed(e, up, "!"))
	expectText(t, e, "first!")
}

func TestEditingARecalledEntryLeavesHistoryUnchanged(t *testing.T) {
	e := remembered("first", "second")
	expectEvents(t, feed(e, up, "\x7f\x7f"))
	expectText(t, e, "seco")
	expectEvents(t, feed(e, up, down))
	expectText(t, e, "second")
}

func TestRememberIgnoresBlankAndConsecutiveDuplicates(t *testing.T) {
	e := remembered("a", "b", "b", "  ", "", "a")
	var seen []string
	for range 4 {
		e.Feed([]byte(up))
		seen = append(seen, e.Text())
	}
	if want := []string{"a", "b", "a", "a"}; !slices.Equal(seen, want) {
		t.Fatalf("history %q, want %q", seen, want)
	}
}

func TestUpAndDownMoveBetweenLinesBeforeHistory(t *testing.T) {
	e := remembered("old")
	expectEvents(t, feed(e, "long first\x1b\rmid\x1b\rlast line", up, "|"))
	expectText(t, e, "long first\nmid|\nlast line")
	expectEvents(t, feed(e, "\x7f", up, "|"))
	expectText(t, e, "lon|g first\nmid\nlast line")
	expectEvents(t, feed(e, "\x7f", up))
	expectText(t, e, "old")
	expectEvents(t, feed(e, down))
	expectText(t, e, "long first\nmid\nlast line")
	expectEvents(t, feed(e, up, up, up, up))
	expectText(t, e, "old")
}

func TestMultiLineEntryIsBrowsedLineByLine(t *testing.T) {
	e := remembered("one\ntwo", "three")
	expectEvents(t, feed(e, up, up, up, "|"))
	expectText(t, e, "one|\ntwo")
	expectEvents(t, feed(e, "\x7f", down, down))
	expectText(t, e, "three")
}

func TestSubmitEndsBrowsing(t *testing.T) {
	e := remembered("first", "second")
	expectEvents(t, feed(e, up, up, "\r"), Event{Kind: Submit, Text: "first"})
	e.Remember("first")
	expectEvents(t, feed(e, up))
	expectText(t, e, "first")
	expectEvents(t, feed(e, up))
	expectText(t, e, "second")
	expectEvents(t, feed(e, down, down))
	expectText(t, e, "")
}

func TestSetReplacesTheBufferWithTheCursorAtTheEnd(t *testing.T) {
	e := New()
	feed(e, "old")
	e.Set("new\ntext")
	expectEvents(t, feed(e, "!"))
	expectText(t, e, "new\ntext!")
}

func TestClearEmptiesTheBuffer(t *testing.T) {
	e := New()
	feed(e, "old")
	e.Clear()
	expectText(t, e, "")
	expectEvents(t, feed(e, "\x04"), Event{Kind: EOF})
}

func TestInputBeyondLimitIsDroppedAndReported(t *testing.T) {
	e := New()
	full := strings.Repeat("a", Limit-2)
	expectEvents(t, feed(e, pasteStart+full+pasteEnd))
	expectEvents(t, feed(e, "€b", "c"), Event{Kind: Truncated})
	expectText(t, e, full+"c")
	expectEvents(t, feed(e, "de\r"), Event{Kind: Truncated}, Event{Kind: Submit, Text: full + "cd"})
	expectText(t, e, "")
}

func TestNewlinesCountTowardsTheLimit(t *testing.T) {
	e := New()
	full := strings.Repeat("a", Limit)
	e.Set(full)
	expectEvents(t, feed(e, "\x1b\r"), Event{Kind: Truncated})
	expectText(t, e, full)
}

func TestDeletingMakesRoomBelowTheLimit(t *testing.T) {
	e := New()
	e.Set(strings.Repeat("€", Limit/3))
	expectEvents(t, feed(e, "a", "\x7f", "bc"), Event{Kind: Truncated})
	if got := e.Text(); !strings.HasSuffix(got, "€b") || len(got) != Limit {
		t.Fatalf("buffer of %d bytes ends %q", len(got), got[len(got)-6:])
	}
}

func TestView(t *testing.T) {
	cases := []struct {
		name, text, keys string
		width            int
		row              string
		cursor           int
	}{
		{"fits", "abc", "", 10, "abc", 3},
		{"cursor inside", "abc", "\x1b[D", 10, "abc", 2},
		{"newline and tab", "a\x1b\rb\tc", "", 10, "a⏎b c", 5},
		{"wide characters take two cells", "日本x", "\x1b[D", 10, "日本x", 4},
		{"combining marks take none", "éx", "", 10, "éx", 2},
		{"scrolls to keep the cursor at the end visible", "abcdefghij", "", 5, "ghij", 4},
		{"shows the start when the cursor is there", "abcdefghij", "\x01", 5, "abcde", 0},
		{"scrolls to a cursor in the middle", "abcdefghij", "\x1b[D\x1b[D\x1b[D", 5, "defgh", 4},
		{"exact fit leaves room for the cursor", "abcde", "", 5, "bcde", 4},
		{"wide character cut at the left edge", "日本語", "", 4, " 語", 3},
		{"wide character cut at the right edge", "ab日", "\x01", 3, "ab", 0},
		{"no width", "abc", "", 0, "", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := New()
			feed(e, c.text, c.keys)
			row, cursor := e.View(c.width)
			if row != c.row || cursor != c.cursor {
				t.Fatalf("View(%d) = %q, %d, want %q, %d", c.width, row, cursor, c.row, c.cursor)
			}
		})
	}
}

func TestViewShowsControlCharactersFromSetSafely(t *testing.T) {
	e := New()
	e.Set("a\x1b[2Jb")
	row, cursor := e.View(20)
	if row != "a�[2Jb" || cursor != 6 {
		t.Fatalf("View = %q, %d", row, cursor)
	}
}

func TestControlCharacterEndsABrokenSequenceAndStillActs(t *testing.T) {
	for _, broken := range []string{"\x1b[1", "\x1bO", "\x1b]0;unterminated", "\x1bP1$"} {
		e := New()
		expectEvents(t, feed(e, "a"+broken, "\x03"), Event{Kind: Interrupt})
		expectText(t, e, "a")
		expectEvents(t, feed(e, "\r"), Event{Kind: Submit, Text: "a"})
	}
}

func TestRememberWhileBrowsingKeepsTheDraft(t *testing.T) {
	e := remembered("first")
	expectEvents(t, feed(e, "draft", up))
	e.Remember("second")
	expectEvents(t, feed(e, down))
	expectText(t, e, "second")
	expectEvents(t, feed(e, down))
	expectText(t, e, "draft")
}

func TestRememberAtTheDraftMakesUpRecallTheNewEntry(t *testing.T) {
	e := remembered("first")
	expectEvents(t, feed(e, "draft"))
	e.Remember("second")
	expectEvents(t, feed(e, up))
	expectText(t, e, "second")
	expectEvents(t, feed(e, down))
	expectText(t, e, "draft")
}

func TestAxonAdditionalEditingKeys(t *testing.T) {
	for _, c := range []struct{ name, text, keys, want string }{
		{"alt delete word forward", "foo bar-baz", "\x01\x1bd", "| bar-baz"},
		{"alt backspace", "foo bar-baz", "\x1b\x7f", "foo bar-|"},
		{"alt control-h", "foo bar", "\x1b\x08", "foo |"},
		{"kill joins lines at end", "one\ntwo", "\x1b[A\x05\x0b", "one|two"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := New()
			e.EnableAxonKeys()
			feed(e, c.text, c.keys, "|")
			expectText(t, e, c.want)
		})
	}
}

func TestFrameWrapsAndKeepsCursorVisible(t *testing.T) {
	e := New()
	e.Set("abcd\nefgh\nij")
	lines, row, col := e.Frame(3, 2)
	if strings.Join(lines, "|") != "h|ij" || row != 1 || col != 2 {
		t.Fatalf("got %q (%d,%d)", lines, row, col)
	}
	e.Feed([]byte("\x01"))
	lines, row, col = e.Frame(3, 2)
	if strings.Join(lines, "|") != "h|ij" || row != 1 || col != 0 {
		t.Fatalf("after home got %q (%d,%d)", lines, row, col)
	}
}

func TestCombiningCharacterEditing(t *testing.T) {
	e := New()
	e.Set("a\u0301b")
	e.Feed([]byte("\x1b[D\x7f"))
	if got := e.Text(); got != "b" {
		t.Fatalf("backspace split combining character: %q", got)
	}
	e.Set("a\u0301b")
	e.Feed([]byte("\x01\x04"))
	if got := e.Text(); got != "b" {
		t.Fatalf("delete split combining character: %q", got)
	}
}

func TestFrameUnicodeAndBounds(t *testing.T) {
	for _, c := range []struct {
		text          string
		width, height int
		want          string
		row, col      int
	}{
		{"你a\nβ", 3, 5, "你a|β", 1, 1},
		{"你x", 1, 3, " |x|", 2, 0},
		{"abc", 3, 2, "abc|", 1, 0},
		{"a\n", 4, 2, "a|", 1, 0},
		{"hello", 0, 3, "", 0, 0},
	} {
		e := New()
		e.Set(c.text)
		lines, row, col := e.Frame(c.width, c.height)
		if strings.Join(lines, "|") != c.want || row != c.row || col != c.col {
			t.Errorf("%q width %d: %q (%d,%d), want %q (%d,%d)", c.text, c.width, lines, row, col, c.want, c.row, c.col)
		}
	}
}

func TestVerticalMovementUsesDisplayColumns(t *testing.T) {
	e := New()
	e.Set("你x\nabz")
	e.Feed([]byte("\x01\x06\x06\x1b[A!"))
	if got := e.Text(); got != "你!x\nabz" {
		t.Fatalf("got %q", got)
	}
}
