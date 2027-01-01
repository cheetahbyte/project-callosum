package tui

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type inlineNode struct {
	text     string
	delim    byte
	n        int
	canOpen  bool
	canClose bool
	opens    []string
	closes   []string
}

// inlineText is inline; with plain set it drops every style and shows a link
// as its text alone. Links are drawn as hyperlinks when links is set.
func inlineText(s string, plain, links bool) string { //nolint:gocognit // legacy state machine kept intact
	if !strings.ContainsAny(s, "*_~`[<\\&!") && !strings.Contains(s, "http") && !strings.Contains(s, "file://") && !strings.Contains(s, "mailto:") {
		return s
	}
	var nodes []inlineNode
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			nodes = append(nodes, inlineNode{text: text.String()})
			text.Reset()
		}
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && isASCIIPunct(s[i+1]):
			text.WriteByte(s[i+1])
			i += 2
		case c == '`':
			n := runLen(s, i)
			if end := findBackticks(s, i+n, n); end >= 0 {
				code := strings.ReplaceAll(s[i+n:end], "\n", " ")
				if len(code) >= 2 && code[0] == ' ' && code[len(code)-1] == ' ' && strings.TrimSpace(code) != "" {
					code = code[1 : len(code)-1]
				}
				flush()
				nodes = append(nodes, inlineNode{text: styleCode + code + styleCodeOff})
				i = end + n
			} else {
				text.WriteString(s[i : i+n])
				i += n
			}
		case c == '!' && i+1 < len(s) && s[i+1] == '[':
			if label, _, n := parseLink(s[i+1:], true); n > 0 {
				flush()
				alt := "[image]"
				if label != "" {
					alt = "[image: " + inlineText(label, true, false) + "]"
				}
				nodes = append(nodes, inlineNode{text: styleDim + alt + styleDimOff})
				i += n + 1
			} else {
				text.WriteByte(c)
				i++
			}
		case c == '[':
			if label, url, n := parseLink(s[i:], false); n > 0 {
				flush()
				out := styleLink + inlineText(label, plain, false) + styleLinkOff
				if url != label && !plain {
					out += " " + styleDim + "(" + url + ")" + styleDimOff
				}
				if links && !plain {
					out = linkWrap(url, out)
				}
				nodes = append(nodes, inlineNode{text: out})
				i += n
			} else {
				text.WriteByte(c)
				i++
			}
		case c == '<':
			if url, n := parseAutolink(s[i:]); n > 0 {
				flush()
				out := styleLink + url + styleLinkOff
				if links && !plain {
					out = linkWrap(url, out)
				}
				nodes = append(nodes, inlineNode{text: out})
				i += n
			} else {
				text.WriteByte(c)
				i++
			}
		case c == '&':
			if r, n := parseEntity(s[i:]); n > 0 {
				text.WriteString(r)
				i += n
			} else {
				text.WriteByte(c)
				i++
			}
		case (c == 'h' || c == 'f' || c == 'm') && (i == 0 || !isWordByte(s[i-1])):
			if n := bareURL(s[i:]); n > 0 {
				flush()
				out := styleLink + s[i:i+n] + styleLinkOff
				if links && !plain {
					out = linkWrap(s[i:i+n], out)
				}
				nodes = append(nodes, inlineNode{text: out})
				i += n
			} else {
				text.WriteByte(c)
				i++
			}
		case c == '*' || c == '_' || c == '~':
			n := runLen(s, i)
			prev, next := ' ', ' '
			if i > 0 {
				prev, _ = utf8.DecodeLastRuneInString(s[:i])
			}
			if i+n < len(s) {
				next, _ = utf8.DecodeRuneInString(s[i+n:])
			}
			left := !unicode.IsSpace(next) && (!isPunct(next) || unicode.IsSpace(prev) || isPunct(prev))
			right := !unicode.IsSpace(prev) && (!isPunct(prev) || unicode.IsSpace(next) || isPunct(next))
			node := inlineNode{text: s[i : i+n], delim: c, n: n, canOpen: left, canClose: right}
			if c == '_' {
				node.canOpen = left && (!right || isPunct(prev))
				node.canClose = right && (!left || isPunct(next))
			}
			if c == '~' && n != 2 {
				node.canOpen, node.canClose = false, false
			}
			flush()
			nodes = append(nodes, node)
			i += n
		default:
			text.WriteByte(c)
			i++
		}
	}
	flush()
	matchEmphasis(nodes)
	var b strings.Builder
	for _, nd := range nodes {
		if nd.delim == 0 {
			b.WriteString(nd.text)
			continue
		}
		for _, c := range nd.closes {
			b.WriteString(c)
		}
		b.WriteString(strings.Repeat(string(nd.delim), nd.n))
		for _, o := range nd.opens {
			b.WriteString(o)
		}
	}
	if plain {
		return stripStyles(b.String())
	}
	return b.String()
}

func stripStyles(s string) string {
	var b strings.Builder
	scan(s, func(t token) {
		if t.kind != tokEsc {
			b.WriteString(t.s)
		}
	})
	return b.String()
}

func isWordByte(c byte) bool {
	return c >= 0x80 || c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// bareURL returns the length of the http, https, file, or mailto URL at the
// start of s, not counting punctuation that ends a sentence, or 0.
func bareURL(s string) int {
	n := 0
	for _, p := range []string{"https://", "http://", "file://", "mailto:"} {
		if strings.HasPrefix(s, p) {
			n = len(p)
			break
		}
	}
	if n == 0 {
		return 0
	}
	end := n
	for end < len(s) && s[end] != ' ' && s[end] != '<' && s[end] != '`' {
		end++
	}
	for end > n {
		c := s[end-1]
		if strings.IndexByte(".,;:!?'\"*_~", c) >= 0 ||
			(c == ')' && strings.Count(s[:end], "(") < strings.Count(s[:end], ")")) ||
			(c == ']' && strings.Count(s[:end], "[") < strings.Count(s[:end], "]")) {
			end--
			continue
		}
		break
	}
	if end == n {
		return 0
	}
	return end
}

func entityName(name string) (string, bool) {
	switch name {
	case "amp":
		return "&", true
	case "lt":
		return "<", true
	case "gt":
		return ">", true
	case "quot":
		return "\"", true
	case "apos":
		return "'", true
	case "nbsp":
		return "\u00a0", true
	case "ndash":
		return "–", true
	case "mdash":
		return "—", true
	case "hellip":
		return "…", true
	case "copy":
		return "©", true
	case "reg":
		return "®", true
	case "trade":
		return "™", true
	case "laquo":
		return "«", true
	case "raquo":
		return "»", true
	case "larr":
		return "←", true
	case "rarr":
		return "→", true
	case "times":
		return "×", true
	case "middot":
		return "·", true
	case "bull":
		return "•", true
	}
	return "", false
}

// parseEntity decodes the entity at the start of s. A numeric entity that
// names a control character stays as written, so that none can reach the
// terminal.
func parseEntity(s string) (string, int) {
	end := strings.IndexByte(s, ';')
	if end < 2 || end > 10 {
		return "", 0
	}
	name := s[1:end]
	if name[0] != '#' {
		r, ok := entityName(name)
		if !ok {
			return "", 0
		}
		return r, end + 1
	}
	digits, base := name[1:], 10
	if digits != "" && (digits[0] == 'x' || digits[0] == 'X') {
		digits, base = digits[1:], 16
	}
	if digits == "" {
		return "", 0
	}
	v := 0
	for _, d := range []byte(digits) {
		var x int
		switch {
		case d >= '0' && d <= '9':
			x = int(d - '0')
		case base == 16 && d >= 'a' && d <= 'f':
			x = int(d-'a') + 10
		case base == 16 && d >= 'A' && d <= 'F':
			x = int(d-'A') + 10
		default:
			return "", 0
		}
		v = v*base + x
	}
	r := rune(v)
	if v < 0x20 || (v >= 0x7f && v < 0xa0) || v > unicode.MaxRune || !utf8.ValidRune(r) {
		return "", 0
	}
	return string(r), end + 1
}

func matchEmphasis(nodes []inlineNode) { //nolint:gocognit // single-pass parser/transform shares cursor state across branches; extracting helpers would add indirection
	for i := 0; i < len(nodes); i++ {
		closer := &nodes[i]
		for closer.delim != 0 && closer.canClose && closer.n > 0 {
			j := i - 1
			for ; j >= 0; j-- {
				o := &nodes[j]
				if o.delim == closer.delim && o.canOpen && o.n > 0 {
					break
				}
			}
			if j < 0 {
				break
			}
			opener := &nodes[j]
			use := 1
			if opener.n >= 2 && closer.n >= 2 {
				use = 2
			}
			open, closeSeq := styleItalic, styleItalicOff
			switch {
			case closer.delim == '~':
				open, closeSeq = styleStrike, styleStrikeOff
			case use == 2:
				open, closeSeq = styleBold, styleBoldOff
			}
			opener.n -= use
			closer.n -= use
			opener.opens = append([]string{open}, opener.opens...)
			closer.closes = append(closer.closes, closeSeq)
			for k := j + 1; k < i; k++ {
				nodes[k].canOpen, nodes[k].canClose = false, false
			}
		}
	}
}

func runLen(s string, i int) int {
	n := 1
	for i+n < len(s) && s[i+n] == s[i] {
		n++
	}
	return n
}

func findBackticks(s string, from, n int) int {
	for i := from; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		m := runLen(s, i)
		if m == n {
			return i
		}
		i += m
	}
	return -1
}

func parseLink(s string, image bool) (label, url string, n int) {
	depth := 0
	end := -1
	for i := 0; i < len(s) && end < 0; i++ {
		switch s[i] {
		case '\\':
			i++
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				end = i
			}
		}
	}
	if end < 0 || (end < 2 && !image) || end+1 >= len(s) || s[end+1] != '(' {
		return "", "", 0
	}
	url, used := parseDestination(s[end+2:])
	if used == 0 {
		return "", "", 0
	}
	return s[1:end], url, end + 2 + used
}

// parseDestination reads a link destination with an optional title and the
// closing parenthesis, returning the destination and the bytes consumed.
func parseDestination(s string) (string, int) { //nolint:gocognit // single-pass parser/transform shares cursor state across branches; extracting helpers would add indirection
	i := 0
	for i < len(s) && s[i] == ' ' {
		i++
	}
	start := i
	var url string
	if i < len(s) && s[i] == '<' {
		end := strings.IndexByte(s[i:], '>')
		if end < 0 || strings.ContainsAny(s[i+1:i+end], " <") {
			return "", 0
		}
		url = s[i+1 : i+end]
		i += end + 1
	} else {
		depth := 0
		for i < len(s) && s[i] != ' ' {
			if s[i] == '(' {
				depth++
			} else if s[i] == ')' {
				if depth == 0 {
					break
				}
				depth--
			}
			i++
		}
		url = s[start:i]
	}
	if url == "" {
		return "", 0
	}
	for i < len(s) && s[i] == ' ' {
		i++
	}
	if i < len(s) && (s[i] == '"' || s[i] == '\'' || s[i] == '(') {
		closer := s[i]
		if closer == '(' {
			closer = ')'
		}
		end := strings.IndexByte(s[i+1:], closer)
		if end < 0 {
			return "", 0
		}
		i += end + 2
		for i < len(s) && s[i] == ' ' {
			i++
		}
	}
	if i >= len(s) || s[i] != ')' {
		return "", 0
	}
	return url, i + 1
}

func parseAutolink(s string) (string, int) {
	end := strings.IndexByte(s, '>')
	if end < 0 {
		return "", 0
	}
	u := s[1:end]
	if strings.ContainsAny(u, " <") || (!strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "mailto:")) {
		return "", 0
	}
	return u, end + 1
}

func isASCIIPunct(c byte) bool {
	return c < 0x80 && c > ' ' && (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z')
}

func isPunct(r rune) bool { return unicode.IsPunct(r) || unicode.IsSymbol(r) }
