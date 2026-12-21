package terminal

import (
	"strings"
	"testing"
)

func TestLiveAnswerSplitUTF8AndCRLF(t *testing.T) {
	var out, diag strings.Builder
	s := &screen{out: &out, err: &diag, outTerm: true, live: true, outLive: true}
	for _, chunk := range []string{"caf\xc3", "\xa9\r", "\n", "\xe7", "\x95", "\x8c"} {
		s.text(chunk)
	}
	s.endAnswer()
	if got, want := out.String(), "café\n界\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestLiveAnswerFlushesIncompleteUTF8BeforeNotice(t *testing.T) {
	var out, diag strings.Builder
	s := &screen{out: &out, err: &diag, outTerm: true, live: true, outLive: true}
	s.text("before \xc3")
	s.breakAnswer()
	s.line("notice", false)
	s.text("after")
	s.endAnswer()
	if got, want := out.String(), "before �\nafter\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := diag.String(); !strings.Contains(got, "notice\n") {
		t.Fatalf("missing notice: %q", got)
	}
}
