package tui

import (
	"bytes"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Click is a left mouse button press, release, or movement with the button
// held (Drag) or not (Hover) at a cell, counted from 0, with modifiers the terminal
// reported. A terminal does not report Cmd.
type Click struct {
	Col, Row         int
	Release          bool
	Drag, Hover      bool
	Shift, Alt, Ctrl bool
}

// Key is decoded terminal input. Exactly one of Rune, Name, Paste,
// Background, Theme, Click, and Focus is set. Name carries "ctrl+" and
// "shift+" prefixes, e.g. "ctrl+c" or "shift+tab"; Alt is reported separately. A mouse
// wheel notch is "wheelup" or "wheeldown"; a left button press or release is
// a Click, and so is pointer motion with or without it held; other mouse
// reports are dropped.
type Key struct {
	Rune  rune
	Name  string
	Alt   bool
	Paste string
	Click *Click

	// Background is the terminal's background color, from the reply to the
	// query that Terminal.QueryBackground sends.
	Background *Color
	Theme      ThemeChange

	// Focus is set when the terminal window gains focus, as reported after
	// the focus reporting that Open turns on.
	Focus bool
}

// ReadKeys decodes keys from r in one goroutine that blocks in Read. The
// channel is closed at the end of input or on a read error.
func ReadKeys(r io.Reader) <-chan Key {
	ch := make(chan Key, 16)
	go func() {
		defer close(ch)
		var d keyDecoder
		buf := make([]byte, 4096)
		for {
			n, err := r.Read(buf)
			for _, k := range d.feed(buf[:n], err != nil) {
				ch <- k
			}
			if err != nil {
				return
			}
		}
	}()
	return ch
}

const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
)

type decodeStatus int

const (
	decoded decodeStatus = iota
	needMore
	startPaste
)

// keyDecoder holds bytes that do not yet form a whole key. A sequence cut
// off at the end of a read waits for the next read; a lone escape byte is a
// key of its own, because a terminal writes a whole sequence at once. No
// clock is involved.
type keyDecoder struct {
	pending []byte
	inPaste bool
	paste   bytes.Buffer
}

func (d *keyDecoder) feed(data []byte, eof bool) []Key { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	d.pending = append(d.pending, data...)
	var keys []Key
	for len(d.pending) > 0 {
		if d.inPaste {
			i := bytes.Index(d.pending, []byte(pasteEnd))
			if i < 0 {
				keep := 0
				if !eof {
					keep = partialSuffix(d.pending, pasteEnd)
				}
				d.paste.Write(d.pending[:len(d.pending)-keep])
				d.pending = d.pending[len(d.pending)-keep:]
				if eof {
					keys = append(keys, d.endPaste())
				}
				break
			}
			d.paste.Write(d.pending[:i])
			d.pending = d.pending[i+len(pasteEnd):]
			keys = append(keys, d.endPaste())
			continue
		}
		k, n, status := decodeKey(d.pending)
		if status == needMore {
			if !eof {
				break
			}
			k, n = Key{Rune: utf8.RuneError}, 1
			if d.pending[0] == 0x1b {
				k = Key{Name: "esc"}
			}
			status = decoded
		}
		d.pending = d.pending[n:]
		if status == startPaste {
			d.inPaste = true
			continue
		}
		if k.Rune != 0 || k.Name != "" || k.Background != nil || k.Theme != 0 || k.Click != nil || k.Focus {
			keys = append(keys, k)
		}
	}
	if len(d.pending) == 0 && cap(d.pending) > 64*1024 {
		d.pending = nil
	}
	return keys
}

func (d *keyDecoder) endPaste() Key {
	s := d.paste.String()
	d.paste.Reset()
	d.inPaste = false
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return Key{Paste: s}
}

func partialSuffix(b []byte, marker string) int {
	for n := min(len(b), len(marker)-1); n > 0; n-- {
		if bytes.HasSuffix(b, []byte(marker[:n])) {
			return n
		}
	}
	return 0
}

func decodeKey(b []byte) (Key, int, decodeStatus) {
	c := b[0]
	switch {
	case c == 0x1b:
		return decodeEscape(b)
	case c == '\r':
		return Key{Name: "enter"}, 1, decoded
	case c == '\n':
		return Key{Name: "ctrl+j"}, 1, decoded
	case c == '\t':
		return Key{Name: "tab"}, 1, decoded
	case c == 0x7f || c == 0x08:
		return Key{Name: "backspace"}, 1, decoded
	case c == 0:
		return Key{Name: "ctrl+space"}, 1, decoded
	case c < 0x1b:
		return Key{Name: "ctrl+" + string(rune('a'+c-1))}, 1, decoded
	case c < 0x20:
		return Key{Name: "ctrl+" + string(rune(c+0x40))}, 1, decoded
	}
	if !utf8.FullRune(b) {
		return Key{}, 0, needMore
	}
	r, size := utf8.DecodeRune(b)
	return Key{Rune: r}, size, decoded
}

func decodeEscape(b []byte) (Key, int, decodeStatus) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	if len(b) == 1 {
		return Key{Name: "esc"}, 1, decoded
	}
	switch b[1] {
	case '[':
		i := 2
		for i < len(b) && b[i] >= 0x30 && b[i] <= 0x3f {
			i++
		}
		for i < len(b) && b[i] >= 0x20 && b[i] <= 0x2f {
			i++
		}
		if i == len(b) {
			return Key{}, 0, needMore
		}
		if b[i] < 0x40 || b[i] > 0x7e {
			return Key{Rune: '[', Alt: true}, 2, decoded
		}
		params := string(b[2:i])
		if b[i] == '~' && params == "200" {
			return Key{}, i + 1, startPaste
		}
		return csiKey(params, b[i]), i + 1, decoded
	case 'O':
		if len(b) == 2 {
			return Key{}, 0, needMore
		}
		if name := ss3Names[b[2]]; name != "" {
			return Key{Name: name}, 3, decoded
		}
		return Key{Rune: 'O', Alt: true}, 2, decoded
	case 0x1b:
		return Key{Name: "esc"}, 1, decoded
	case ']':
		if n := commonPrefix(b, bgReplyPrefix); n < len(bgReplyPrefix) {
			if n == len(b) {
				return Key{}, 0, needMore
			}
			return Key{Rune: ']', Alt: true}, 2, decoded
		}
		return decodeBackground(b)
	}
	k, n, status := decodeKey(b[1:])
	if status != decoded {
		return k, 0, status
	}
	k.Alt = true
	return k, n + 1, decoded
}

// maxOSC bounds a reply that never ends, so that input is not held back
// forever.
const maxOSC = 256

func commonPrefix(b []byte, marker string) int {
	n := 0
	for n < len(b) && n < len(marker) && b[n] == marker[n] {
		n++
	}
	return n
}

// decodeBackground consumes the whole OSC 11 reply that b starts with, ended
// by BEL or by ESC \. A malformed reply is consumed and dropped, so that no
// part of it reaches the editor.
func decodeBackground(b []byte) (Key, int, decodeStatus) {
	for i := len(bgReplyPrefix); i < len(b) && i < maxOSC; i++ {
		var end int
		switch {
		case b[i] == 0x07:
			end = i + 1
		case b[i] == 0x1b && i+1 == len(b):
			return Key{}, 0, needMore
		case b[i] == 0x1b && b[i+1] == '\\':
			end = i + 2
		case b[i] == 0x1b:
			return Key{}, i, decoded
		default:
			continue
		}
		if c, ok := parseBackground(string(b[len(bgReplyPrefix):i])); ok {
			return Key{Background: &c}, end, decoded
		}
		return Key{}, end, decoded
	}
	if len(b) < maxOSC {
		return Key{}, 0, needMore
	}
	return Key{}, maxOSC, decoded
}

var ss3Names = map[byte]string{
	'A': "up", 'B': "down", 'C': "right", 'D': "left", 'H': "home", 'F': "end",
	'P': "f1", 'Q': "f2", 'R': "f3", 'S': "f4",
}

var csiFinalNames = map[byte]string{
	'A': "up", 'B': "down", 'C': "right", 'D': "left", 'H': "home", 'F': "end",
	'P': "f1", 'Q': "f2", 'R': "f3", 'S': "f4",
}

var csiTildeNames = map[int]string{
	1: "home", 2: "insert", 3: "delete", 4: "end", 5: "pageup", 6: "pagedown", 7: "home", 8: "end",
	15: "f5", 17: "f6", 18: "f7", 19: "f8", 20: "f9", 21: "f10", 23: "f11", 24: "f12",
}

// csiKey names a CSI sequence. Unknown sequences give an empty Key, which
// ReadKeys drops.
func csiKey(params string, final byte) Key {
	if final == 'n' {
		switch params {
		case "?997;1":
			return Key{Theme: ThemeDark}
		case "?997;2":
			return Key{Theme: ThemeLight}
		}
		return Key{}
	}
	if rest, ok := strings.CutPrefix(params, "<"); ok && (final == 'M' || final == 'm') {
		return mouseKey(rest, final)
	}
	var nums []int
	for _, p := range strings.Split(params, ";") {
		p, _, _ = strings.Cut(p, ":")
		n, err := strconv.Atoi(p)
		if err != nil {
			n = 0
		}
		nums = append(nums, n)
	}
	arg := func(i, def int) int {
		if i < len(nums) && nums[i] > 0 {
			return nums[i]
		}
		return def
	}
	mod := arg(1, 1) - 1
	var k Key
	switch {
	case final == 'Z':
		return Key{Name: "shift+tab"}
	case final == 'I' && params == "":
		return Key{Focus: true}
	case final == 'O' && params == "":
		return Key{}
	case final == '~' && arg(0, 0) == 27:
		k = codeKey(arg(2, 0))
	case final == '~':
		k.Name = csiTildeNames[arg(0, 0)]
	case final == 'u':
		k = codeKey(arg(0, 0))
	default:
		k.Name = csiFinalNames[final]
	}
	if k.Name == "" && k.Rune == 0 {
		return Key{}
	}
	return withModifiers(k, mod)
}

func codeKey(code int) Key {
	switch code {
	case 13:
		return Key{Name: "enter"}
	case 9:
		return Key{Name: "tab"}
	case 27:
		return Key{Name: "esc"}
	case 127, 8:
		return Key{Name: "backspace"}
	}
	if code >= 0x20 && code <= utf8.MaxRune {
		return Key{Rune: rune(code)}
	}
	return Key{}
}

func withModifiers(k Key, mod int) Key {
	shift, alt, ctrl, meta := mod&1 != 0, mod&2 != 0, mod&4 != 0, mod&8 != 0
	k.Alt = alt || meta
	if k.Rune != 0 {
		if ctrl {
			return Key{Name: "ctrl+" + string(unicode.ToLower(k.Rune)), Alt: k.Alt}
		}
		if shift {
			k.Rune = unicode.ToUpper(k.Rune)
		}
		return k
	}
	if shift {
		k.Name = "shift+" + k.Name
	}
	if ctrl {
		k.Name = "ctrl+" + k.Name
	}
	return k
}

// mouseKey names an SGR mouse report "<button;column;row" ended by M for a
// press and wheel notch, or m for a release. The wheel is a key, and so is
// the left button; its modifier bits are 4 for Shift, 8 for Alt, and 16 for
// Ctrl.
func mouseKey(params string, final byte) Key {
	fields := strings.Split(params, ";")
	b, err := strconv.Atoi(fields[0])
	if err != nil || b < 0 {
		return Key{}
	}
	drag := b&32 != 0
	b &^= 32
	if drag && (b&64 != 0 || final != 'M') {
		return Key{}
	}
	if b&64 != 0 {
		if final != 'M' {
			return Key{}
		}
		switch b & 3 {
		case 0:
			return Key{Name: "wheelup"}
		case 1:
			return Key{Name: "wheeldown"}
		}
		return Key{}
	}
	hover := drag && b&3 == 3
	if (!hover && b&3 != 0) || b&128 != 0 || len(fields) != 3 {
		return Key{}
	}
	col, errC := strconv.Atoi(fields[1])
	row, errR := strconv.Atoi(fields[2])
	if errC != nil || errR != nil || col < 1 || row < 1 {
		return Key{}
	}
	return Key{Click: &Click{Col: col - 1, Row: row - 1, Release: final == 'm', Drag: drag && !hover, Hover: hover, Shift: b&4 != 0, Alt: b&8 != 0, Ctrl: b&16 != 0}}
}
