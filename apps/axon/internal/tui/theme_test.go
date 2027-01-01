package tui

import (
	"reflect"
	"testing"
)

func decodeAll(chunks ...string) []Key {
	var d keyDecoder
	var keys []Key
	for _, c := range chunks {
		keys = append(keys, d.feed([]byte(c), false)...)
	}
	return keys
}

func TestBackgroundReply(t *testing.T) {
	white := &Color{255, 255, 255}
	cases := []struct {
		name   string
		chunks []string
		want   []Key
	}{
		{"BEL", []string{"\x1b]11;rgb:ffff/ffff/ffff\x07"}, []Key{{Background: white}}},
		{"ST", []string{"\x1b]11;rgb:ffff/ffff/ffff\x1b\\"}, []Key{{Background: white}}},
		{"two digits", []string{"\x1b]11;rgb:ff/00/80\x07"}, []Key{{Background: &Color{255, 0, 128}}}},
		{"one digit", []string{"\x1b]11;rgb:f/0/8\x07"}, []Key{{Background: &Color{255, 0, 136}}}},
		{"split in the prefix", []string{"\x1b]1", "1;rgb:0000/0000/0000\x07"}, []Key{{Background: &Color{}}}},
		{"split in the value", []string{"\x1b]11;rgb:0000/00", "00/0000\x07"}, []Key{{Background: &Color{}}}},
		{"split before the ST", []string{"\x1b]11;rgb:0000/0000/0000\x1b", "\\"}, []Key{{Background: &Color{}}}},
		{"byte by byte", []string{"\x1b]", "1", "1", ";", "r", "g", "b", ":", "f", "/", "f", "/", "f", "\x07"}, []Key{{Background: &Color{255, 255, 255}}}},
		{"typing around it", []string{"a\x1b]11;rgb:ffff/ffff/ffff\x07b"}, []Key{{Rune: 'a'}, {Background: white}, {Rune: 'b'}}},
		{"wrong form", []string{"\x1b]11;nonsense\x07x"}, []Key{{Rune: 'x'}}},
		{"too few components", []string{"\x1b]11;rgb:ffff/ffff\x07x"}, []Key{{Rune: 'x'}}},
		{"not hex", []string{"\x1b]11;rgb:zz/00/00\x07x"}, []Key{{Rune: 'x'}}},
		{"too many digits", []string{"\x1b]11;rgb:fffff/0/0\x07x"}, []Key{{Rune: 'x'}}},
		{"interrupted by another escape", []string{"\x1b]11;rgb:ff\x1b[Ax"}, []Key{{Name: "up"}, {Rune: 'x'}}},
		{"alt+] is not a reply", []string{"\x1b]x"}, []Key{{Rune: ']', Alt: true}, {Rune: 'x'}}},
		{"other OSC is not a reply", []string{"\x1b]0;title\x07"}, []Key{{Rune: ']', Alt: true}, {Rune: '0'}, {Rune: ';'}, {Rune: 't'}, {Rune: 'i'}, {Rune: 't'}, {Rune: 'l'}, {Rune: 'e'}, {Name: "ctrl+g"}}},
	}
	for _, c := range cases {
		if got := decodeAll(c.chunks...); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestBackgroundReplyNeverEndingIsBounded(t *testing.T) {
	var d keyDecoder
	d.feed([]byte("\x1b]11;rgb:"), false)
	var keys []Key
	for range 100 {
		keys = append(keys, d.feed([]byte("0000"), false)...)
	}
	keys = append(keys, d.feed([]byte("z"), false)...)
	if len(keys) == 0 || keys[len(keys)-1].Rune != 'z' {
		t.Fatalf("input after a reply that never ends is held back: %+v", keys)
	}
}

func TestColorIsLight(t *testing.T) {
	cases := []struct {
		c    Color
		want bool
	}{
		{Color{255, 255, 255}, true},
		{Color{0, 0, 0}, false},
		{Color{0xfd, 0xf6, 0xe3}, true},
		{Color{0x1e, 0x1e, 0x2e}, false},
		{Color{0x00, 0x2b, 0x36}, false},
		{Color{0x80, 0x80, 0x80}, true},
		{Color{0x7f, 0x7f, 0x7f}, false},
		{Color{0, 0, 255}, false},
		{Color{0, 255, 0}, true},
	}
	for _, c := range cases {
		if got := c.c.IsLight(); got != c.want {
			t.Errorf("%+v: got %v, want %v", c.c, got, c.want)
		}
	}
}

func TestShade(t *testing.T) {
	t.Setenv("COLORTERM", "truecolor")
	if got := Shade(true); got != "\x1b[48;2;238;238;238m" {
		t.Errorf("light truecolor: %q", got)
	}
	if got := Shade(false); got != "\x1b[48;2;52;52;52m" {
		t.Errorf("dark truecolor: %q", got)
	}
	t.Setenv("COLORTERM", "24bit")
	if got := Shade(false); got != "\x1b[48;2;52;52;52m" {
		t.Errorf("dark 24bit: %q", got)
	}
	t.Setenv("COLORTERM", "")
	if got := Shade(true); got != "\x1b[48;5;255m" {
		t.Errorf("light 256: %q", got)
	}
	if got := Shade(false); got != "\x1b[48;5;237m" {
		t.Errorf("dark 256: %q", got)
	}
}

func TestAccentColorFollowsColorterm(t *testing.T) {
	violet, ok := parseHex(DefaultAccent)
	if !ok {
		t.Fatal("DefaultAccent does not parse")
	}
	for _, c := range []struct {
		truecolor bool
		want      string
	}{
		{true, "38;2;167;139;250"},
		{false, "38;5;141"},
	} {
		if got := accentColor(violet, c.truecolor); got != c.want {
			t.Errorf("accentColor(%v) = %q, want %q", c.truecolor, got, c.want)
		}
	}
	for ct, want := range map[string]bool{"truecolor": true, "24bit": true, "": false, "256color": false} {
		t.Setenv("COLORTERM", ct)
		if got := trueColor(); got != want {
			t.Errorf("COLORTERM=%q: trueColor() = %v, want %v", ct, got, want)
		}
	}
}

func TestSetAccent(t *testing.T) {
	t.Setenv("COLORTERM", "truecolor")
	defer SetAccent(DefaultAccent)
	if !SetAccent("#D97757") || StyleAccent != "\x1b[38;2;217;119;87m" {
		t.Errorf("StyleAccent = %q", StyleAccent)
	}
	for _, bad := range []string{"", "red", "#12345", "#GGGGGG"} {
		if SetAccent(bad) {
			t.Errorf("SetAccent(%q) accepted", bad)
		}
	}
	if StyleAccent != "\x1b[38;2;217;119;87m" {
		t.Errorf("a rejected value changed the accent: %q", StyleAccent)
	}
}
