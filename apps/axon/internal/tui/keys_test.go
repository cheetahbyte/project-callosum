package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func names(keys []Key) string {
	var out []string
	for _, k := range keys {
		switch {
		case k.Name != "":
			out = append(out, k.Name)
		case k.Rune != 0:
			out = append(out, "'"+string(k.Rune)+"'")
		case k.Click != nil:
			out = append(out, clickName(k.Click))
		default:
			out = append(out, "?")
		}
	}
	return strings.Join(out, " ")
}

func clickName(c *Click) string {
	name := "press"
	if c.Hover {
		name = "hover"
	}
	if c.Release {
		name = "release"
	}
	if c.Drag {
		name = "drag"
	}
	name += fmt.Sprintf("@%d,%d", c.Col, c.Row)
	for _, m := range []struct {
		on   bool
		name string
	}{{c.Shift, "+shift"}, {c.Alt, "+alt"}, {c.Ctrl, "+ctrl"}} {
		if m.on {
			name += m.name
		}
	}
	return name
}

func TestMouseWheelKeys(t *testing.T) {
	cases := []struct {
		name   string
		chunks []string
		want   string
	}{
		{"wheel up", []string{"\x1b[<64;10;5M"}, "wheelup"},
		{"wheel down", []string{"\x1b[<65;10;5M"}, "wheeldown"},
		{"wheel with shift", []string{"\x1b[<68;1;1M"}, "wheelup"},
		{"wheel with ctrl and alt", []string{"\x1b[<89;100;200M"}, "wheeldown"},
		{"several notches in one read", []string{"\x1b[<64;1;1M\x1b[<64;1;1M\x1b[<65;1;1M"}, "wheelup wheelup wheeldown"},
		{"click press", []string{"\x1b[<0;10;5M"}, "press@9,4"},
		{"click release", []string{"\x1b[<0;10;5m"}, "release@9,4"},
		{"click with shift", []string{"\x1b[<4;1;1M"}, "press@0,0+shift"},
		{"click with alt", []string{"\x1b[<8;2;3m"}, "release@1,2+alt"},
		{"click with ctrl", []string{"\x1b[<16;2;3M"}, "press@1,2+ctrl"},
		{"click with every modifier", []string{"\x1b[<28;2;3M"}, "press@1,2+shift+alt+ctrl"},
		{"press and release", []string{"\x1b[<0;7;8M\x1b[<0;7;8m"}, "press@6,7 release@6,7"},
		{"drag ends elsewhere", []string{"\x1b[<0;7;8M\x1b[<0;9;8m"}, "press@6,7 release@8,7"},
		{"press split across reads", []string{"\x1b[<0;1", "2;34M"}, "press@11,33"},
		{"middle click", []string{"\x1b[<1;10;5M"}, ""},
		{"drag motion", []string{"\x1b[<32;10;5M"}, "drag@9,4"},
		{"drag with shift", []string{"\x1b[<36;10;5M"}, "drag@9,4+shift"},
		{"press drag release", []string{"\x1b[<0;2;2M\x1b[<32;3;2M\x1b[<32;4;3M\x1b[<0;4;3m"}, "press@1,1 drag@2,1 drag@3,2 release@3,2"},
		{"middle drag", []string{"\x1b[<33;10;5M"}, ""},
		{"right drag", []string{"\x1b[<34;10;5M"}, ""},
		{"drag release flag is ignored", []string{"\x1b[<32;10;5m"}, ""},
		{"wheel with motion bit", []string{"\x1b[<96;10;5M"}, ""},
		{"zero coordinate", []string{"\x1b[<0;0;5M"}, ""},
		{"missing row", []string{"\x1b[<0;5M"}, ""},
		{"wheel between clicks", []string{"\x1b[<0;1;1M\x1b[<64;1;1M\x1b[<0;1;1m"}, "press@0,0 wheelup release@0,0"},
		{"right click", []string{"\x1b[<2;10;5M"}, ""},
		{"motion", []string{"\x1b[<35;10;5M"}, "hover@9,4"},
		{"wheel release is ignored", []string{"\x1b[<64;10;5m"}, ""},
		{"split after the bracket", []string{"\x1b[", "<64;10;5M"}, "wheelup"},
		{"split after the less-than", []string{"\x1b[<", "64;10;5M"}, "wheelup"},
		{"split in the numbers", []string{"\x1b[<6", "4;1", "0;5", "M"}, "wheelup"},
		{"split before the final byte", []string{"\x1b[<65;10;5", "M"}, "wheeldown"},
		{"click then text", []string{"\x1b[<0;3;4Mab"}, "press@2,3 'a' 'b'"},
		{"text around a wheel notch", []string{"a\x1b[<64;1;1Mb"}, "'a' wheelup 'b'"},
		{"two reports split between them", []string{"\x1b[<0;3;4M\x1b[<6", "4;3;4M"}, "press@2,3 wheelup"},
		{"large coordinates", []string{"\x1b[<64;1234;5678M"}, "wheelup"},
	}
	for _, c := range cases {
		keys := decodeAll(c.chunks...)
		if got := names(keys); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
		for _, k := range keys {
			if k.Rune == '<' || k.Rune == ';' || k.Rune == '[' {
				t.Errorf("%s: mouse bytes leaked as text: %+v", c.name, k)
			}
		}
	}
}

func TestThemeNotifications(t *testing.T) {
	keys := decodeAll("a\x1b[", "?99", "7;2", "n\x1b[?2031;1$y\x1b[?997;3n\x1b[?997;1", "nb")
	want := []Key{{Rune: 'a'}, {Theme: ThemeLight}, {Theme: ThemeDark}, {Rune: 'b'}}
	if !slices.Equal(keys, want) {
		t.Fatalf("got %+v, want %+v", keys, want)
	}
}

func TestScrollKeysAreNamed(t *testing.T) {
	cases := map[string]string{
		"\x1b[5~":   "pageup",
		"\x1b[6~":   "pagedown",
		"\x1b[1;2A": "shift+up",
		"\x1b[1;2B": "shift+down",
		"\x1b[1;5A": "ctrl+up",
		"\x1b[1;5B": "ctrl+down",
		"\x1b[1;5H": "ctrl+home",
		"\x1b[1;5F": "ctrl+end",
		"\x1b[H":    "home",
		"\x1b[F":    "end",
	}
	for seq, want := range cases {
		if got := names(decodeAll(seq)); got != want {
			t.Errorf("%q: got %q, want %q", seq, got, want)
		}
	}
}

func TestEnterKeyVariants(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  Key
	}{
		{"enter", "\r", Key{Name: "enter"}},
		{"option as meta: ESC then CR", "\x1b\r", Key{Name: "enter", Alt: true}},
		{"kitty alt+enter", "\x1b[13;3u", Key{Name: "enter", Alt: true}},
		{"modifyOtherKeys alt+enter", "\x1b[27;3;13~", Key{Name: "enter", Alt: true}},
		{"kitty shift+enter", "\x1b[13;2u", Key{Name: "shift+enter"}},
		{"modifyOtherKeys shift+enter", "\x1b[27;2;13~", Key{Name: "shift+enter"}},
		{"kitty shift+alt+enter", "\x1b[13;4u", Key{Name: "shift+enter", Alt: true}},
		{"ctrl+j", "\n", Key{Name: "ctrl+j"}},
	}
	for _, c := range cases {
		keys := decodeAll(c.input)
		if len(keys) != 1 || keys[0] != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, keys, c.want)
		}
	}
}
