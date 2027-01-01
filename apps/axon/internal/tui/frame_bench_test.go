package tui

import (
	"fmt"
	"testing"
)

// BenchmarkTypingFrame measures one key edit and its repaint through frame
// composition, excluding terminal I/O and transcript setup.
func BenchmarkTypingFrame(b *testing.B) {
	const w, h = 120, 40
	bw := BoxWidth(w, false)
	tr := NewTranscript(MaxTranscriptLines, MaxTranscriptBytes)
	tr.userShade = "\x1b[48;5;236m"
	const reply = "## Import report for batch %d\n\n" +
		"The importer now preserves **display names** such as `東京` and `café`. The original CSV is unchanged.\n\n" +
		"- Blank rows are skipped before validation.\n" +
		"- Duplicate IDs are listed with their source row numbers.\n" +
		"- The summary includes both accepted and rejected rows.\n\n" +
		"```text\nsource: fixtures/people-%02d.csv\naccepted: %d\nrejected: 3\n```\n\n" +
		"See [the import guide](https://example.com/imports) for the expected column order.\n"
	for batch := 1; batch <= 12; batch++ {
		prompt := fmt.Sprintf("Summarize what changed in the CSV import and check sample batch %d.", batch)
		tr.append(metaUser, UserBlock(prompt, bw, ""))
		tr.Append(RenderMarkdown(fmt.Sprintf(reply, batch, batch, 240+batch), bw)...)
	}

	e := NewEditor(nil)
	in := frameInput{
		w: w, h: h, tr: tr, memo: &rowMemo{},
		hintLeft: "local model", hintRight: "ctrl+p commands · ctrl+c quit",
		status: "axon / workspace  ·  12k tokens",
	}
	repaint := func() frame {
		in.box, in.boxRow, in.boxCol = e.RenderBox(bw, 1)
		f := composeFrame(in)
		in.boxTop = f.boxTop
		return f
	}
	repaint() // Screen already painted the transcript before the first key.
	const text = "Please add a regression test for duplicate IDs in the CSV with names like 東京 and café."
	var keys []Key
	for _, r := range text {
		keys = append(keys, Key{Rune: r})
	}
	keys = append(keys, Key{Name: "backspace"}, Key{Rune: '!'}, Key{Name: "ctrl+u"})

	b.ReportAllocs()
	var f frame
	i := 0
	for b.Loop() {
		e.Handle(keys[i])
		f = repaint()
		i++
		if i == len(keys) {
			i = 0
		}
	}
	if len(f.rows) != h || !f.cursor {
		b.Fatalf("expected a %d-row frame with a cursor, got %d rows (cursor %v)", h, len(f.rows), f.cursor)
	}
}
