package terminal

import (
	"strings"
	"testing"
)

func TestVisibleShowsControlCharactersInsteadOfObeyingThem(t *testing.T) {
	cases := map[string]struct{ in, want string }{
		"plain":            {"héllo 世界\n\tcode\n", "héllo 世界\n\tcode\n"},
		"title":            {"a\x1b]0;pwned\x07b", "a^[]0;pwned^Gb"},
		"color":            {"\x1b[31mred\x1b[0m", "^[[31mred^[[0m"},
		"clipboard":        {"\x1b]52;c;ZXZpbA==\x1b\\", "^[]52;c;ZXZpbA==^[\\"},
		"bell and del":     {"ding\a\x7f", "ding^G^?"},
		"8-bit CSI":        {"x\u009b2Jy", "x^[[2Jy"},
		"crlf":             {"one\r\ntwo\r\n", "one\ntwo\n"},
		"overwrite":        {"safe\rrm -rf ~", "safe^Mrm -rf ~"},
		"trailing cr":      {"line\r", "line"},
		"backspace":        {"abc\b\b\bxyz", "abc^H^H^Hxyz"},
		"invalid utf-8":    {"a\xffb", "a�b"},
		"lone C2 is legal": {" nbsp", " nbsp"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := Visible(c.in); got != c.want {
				t.Fatalf("Visible(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestVisibleWriterNeutralizesEachWrite(t *testing.T) {
	var b strings.Builder
	w := VisibleWriter(&b)
	for _, chunk := range []string{"start \x1b", "[2J", " end\r\n"} {
		n, err := w.Write([]byte(chunk))
		if err != nil || n != len(chunk) {
			t.Fatalf("Write(%q) = %d, %v", chunk, n, err)
		}
	}
	if got := b.String(); got != "start ^[[2J end\n" || strings.ContainsRune(got, 0x1b) {
		t.Fatalf("wrote %q", got)
	}
}
