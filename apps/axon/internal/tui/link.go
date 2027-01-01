package tui

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
)

const (
	maxLinkBytes = 2000
	linkClose    = "\x1b]8;;\x1b\\"
	linkPrefix   = "\x1b]8;"
	linkEnd      = "\x1b\\"
)

// linkID marks the hyperlinks this process wrote. It is the id parameter of
// every OSC 8 opener, so that scan can tell the renderer's sequences from
// ones that arrive inside model text, which a guess cannot forge.
var linkID = sync.OnceValue(func() string {
	var b [8]byte
	rand.Read(b[:])
	return "id=" + hex.EncodeToString(b[:])
})

// callScheme starts the address of a link to a tool call's result. Such a
// link only marks where a click opens the result in axon: it is never
// written to the terminal, so the terminal cannot try to open it.
const callScheme = "axon:call/"

// CallLink draws text as a link to the result of the tool call callID.
func CallLink(callID, text string) string {
	if callID == "" {
		return text
	}
	return linkWrap(callScheme+callID, text)
}

// CallOf returns the tool call that a link address from LinkAt points to.
func CallOf(url string) (callID string, ok bool) {
	id, ok := strings.CutPrefix(url, callScheme)
	return id, ok && id != ""
}

// linkable reports whether url has a scheme that is drawn as a hyperlink.
func linkable(url string) bool {
	for _, p := range []string{"http://", "https://", "mailto:", "file://", callScheme} {
		if len(url) > len(p) && strings.EqualFold(url[:len(p)], p) {
			return true
		}
	}
	return false
}

// cleanURL returns url with every byte outside printable ASCII percent-
// encoded, so that it cannot end or extend the escape sequence it goes in.
// It reports false for a URL that is not linkable or too long.
func cleanURL(url string) (string, bool) {
	if !linkable(url) || len(url) > maxLinkBytes {
		return "", false
	}
	var b strings.Builder
	for i := 0; i < len(url); i++ {
		c := url[i]
		if c <= 0x20 || c >= 0x7f {
			b.WriteByte('%')
			b.WriteByte("0123456789ABCDEF"[c>>4])
			b.WriteByte("0123456789ABCDEF"[c&15])
			continue
		}
		b.WriteByte(c)
	}
	if b.Len() > maxLinkBytes {
		return "", false
	}
	return b.String(), true
}

// linkOpen is the sequence that starts a hyperlink to url, or "" when url
// is drawn without one.
func linkOpen(url string) string {
	u, ok := cleanURL(url)
	if !ok {
		return ""
	}
	return linkPrefix + linkID() + ";" + u + linkEnd
}

// linkWrap draws text as a hyperlink to url when it can be one.
func linkWrap(url, text string) string {
	if open := linkOpen(url); open != "" {
		return open + text + linkClose
	}
	return text
}

func isLinkSeq(s string) bool { return len(s) > 1 && s[1] == ']' }

func isLinkClose(s string) bool { return strings.HasSuffix(s, ";"+linkEnd) }

// linkURL is the address a hyperlink opener points to.
func linkURL(seq string) string {
	if isLinkClose(seq) {
		return ""
	}
	_, u, _ := strings.Cut(seq[len(linkPrefix):len(seq)-len(linkEnd)], ";")
	return u
}

// linkSeqLen returns the length of the OSC 8 sequence at the start of s when
// this process wrote it, and 0 for anything else.
func linkSeqLen(s string) int {
	if !strings.HasPrefix(s, linkPrefix) {
		return 0
	}
	rest := s[len(linkPrefix):]
	rest = rest[:min(len(rest), maxLinkBytes+len(linkID())+2+len(linkEnd))]
	end := strings.Index(rest, linkEnd)
	if end < 0 {
		return 0
	}
	params, uri, ok := strings.Cut(rest[:end], ";")
	if !ok {
		return 0
	}
	if uri == "" {
		if params != "" {
			return 0
		}
		return len(linkPrefix) + end + len(linkEnd)
	}
	if params != linkID() || len(uri) > maxLinkBytes {
		return 0
	}
	for i := 0; i < len(uri); i++ {
		if uri[i] <= 0x20 || uri[i] >= 0x7f {
			return 0
		}
	}
	return len(linkPrefix) + end + len(linkEnd)
}

// linkSpan is a hyperlink on one painted row: the cells from start up to
// but not including end.
type linkSpan struct {
	start, end int
	url        string
}

// rowLinks returns the hyperlinks of one row. A link still open at the end
// of the row ends there.
func rowLinks(row string) []linkSpan {
	var spans []linkSpan
	col := 0
	open := -1
	url := ""
	scan(row, func(t token) {
		if t.kind == tokEsc {
			if !isLinkSeq(t.s) {
				return
			}
			if open >= 0 && col > open {
				spans = append(spans, linkSpan{open, col, url})
			}
			open, url = -1, ""
			if u := linkURL(t.s); u != "" {
				open, url = col, u
			}
			return
		}
		col += t.w
	})
	if open >= 0 && col > open {
		spans = append(spans, linkSpan{open, col, url})
	}
	return spans
}

// stripCallLinks removes the openers of call links, and the closers that end
// them, from a row about to be written, keeping every other sequence.
func stripCallLinks(row string) string {
	var b strings.Builder
	inCall := false
	for i := 0; i < len(row); {
		j := strings.Index(row[i:], linkPrefix)
		if j < 0 {
			b.WriteString(row[i:])
			break
		}
		b.WriteString(row[i : i+j])
		i += j
		n := linkSeqLen(row[i:])
		if n == 0 {
			b.WriteString(linkPrefix)
			i += len(linkPrefix)
			continue
		}
		seq := row[i : i+n]
		i += n
		switch _, call := CallOf(linkURL(seq)); {
		case call:
			inCall = true
			continue
		case isLinkClose(seq) && inCall:
			inCall = false
			continue
		}
		b.WriteString(seq)
	}
	return b.String()
}
