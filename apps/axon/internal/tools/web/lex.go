package web

import (
	"strings"
)

type tokenKind uint8

const (
	tokText tokenKind = iota
	tokStart
	tokEnd
)

type token struct {
	kind  tokenKind
	name  string // lowercase, for tags
	attrs string // raw attribute text of a start tag
	text  string // raw text, entities not decoded
	self  bool
}

// lexer splits HTML into text and tags in one pass. Comments, doctypes, and
// processing instructions produce no tokens. Anything unterminated ends the
// input.
type lexer struct {
	s   string
	pos int
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

var rawTextTags = map[string]bool{"script": true, "style": true, "title": true, "textarea": true}

func (l *lexer) next() (token, bool) { //nolint:gocognit // single-pass parser/transform shares cursor state across branches; extracting helpers would add indirection
	for l.pos < len(l.s) {
		s, i := l.s, l.pos
		if s[i] != '<' || i+1 >= len(s) {
			return l.text(i), true
		}
		switch c := s[i+1]; {
		case c == '!' || c == '?':
			if strings.HasPrefix(s[i:], "<!--") {
				end := strings.Index(s[i+4:], "-->")
				if end < 0 {
					l.pos = len(s)
				} else {
					l.pos = i + 4 + end + 3
				}
				continue
			}
			end := strings.IndexByte(s[i:], '>')
			if end < 0 {
				l.pos = len(s)
			} else {
				l.pos = i + end + 1
			}
		case c == '/' && i+2 < len(s) && isLetter(s[i+2]):
			j := i + 2
			for j < len(s) && !isSpace(s[j]) && s[j] != '>' && s[j] != '/' {
				j++
			}
			name := strings.ToLower(s[i+2 : j])
			end := strings.IndexByte(s[j:], '>')
			if end < 0 {
				l.pos = len(s)
			} else {
				l.pos = j + end + 1
			}
			return token{kind: tokEnd, name: name}, true
		case isLetter(c):
			return l.startTag(i), true
		default:
			return l.text(i), true
		}
	}
	return token{}, false
}

// text reads up to the next "<" that begins a tag, comment, or declaration.
func (l *lexer) text(from int) token {
	s := l.s
	j := from + 1
	for j < len(s) {
		k := strings.IndexByte(s[j:], '<')
		if k < 0 {
			j = len(s)
			break
		}
		j += k
		if j+1 < len(s) && (isLetter(s[j+1]) || s[j+1] == '/' && j+2 < len(s) && isLetter(s[j+2]) || s[j+1] == '!' || s[j+1] == '?') {
			break
		}
		j++
	}
	l.pos = j
	return token{kind: tokText, text: s[from:j]}
}

func (l *lexer) startTag(i int) token {
	s := l.s
	j := i + 1
	for j < len(s) && !isSpace(s[j]) && s[j] != '>' && s[j] != '/' {
		j++
	}
	name := strings.ToLower(s[i+1 : j])
	attrStart := j
	var prev byte
	for j < len(s) && s[j] != '>' {
		c := s[j]
		if (c == '"' || c == '\'') && prev == '=' {
			end := strings.IndexByte(s[j+1:], c)
			if end < 0 {
				j = len(s)
				break
			}
			j += end + 2
			prev = c
			continue
		}
		if !isSpace(c) {
			prev = c
		}
		j++
	}
	if j >= len(s) {
		l.pos = len(s)
		return token{kind: tokText}
	}
	attrs := s[attrStart:j]
	l.pos = j + 1
	tok := token{kind: tokStart, name: name, attrs: attrs, self: strings.HasSuffix(attrs, "/")}
	return tok
}

// rawText returns the text up to the closing tag of a raw-text element and
// moves past it, leaving the closing tag to be read next.
func (l *lexer) rawText(name string) string {
	s := l.s
	from := l.pos
	for j := from; j < len(s); {
		k := strings.IndexByte(s[j:], '<')
		if k < 0 {
			break
		}
		j += k
		if j+2+len(name) <= len(s) && s[j+1] == '/' && strings.EqualFold(s[j+2:j+2+len(name)], name) &&
			(j+2+len(name) == len(s) || !isLetter(s[j+2+len(name)])) {
			l.pos = j
			return s[from:j]
		}
		j++
	}
	l.pos = len(s)
	return s[from:]
}

// attr returns the value of the named attribute in raw attribute text.
func attr(attrs, name string) (string, bool) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	i := 0
	for i < len(attrs) {
		for i < len(attrs) && (isSpace(attrs[i]) || attrs[i] == '/') {
			i++
		}
		start := i
		for i < len(attrs) && !isSpace(attrs[i]) && attrs[i] != '=' && attrs[i] != '/' {
			i++
		}
		key := attrs[start:i]
		for i < len(attrs) && isSpace(attrs[i]) {
			i++
		}
		val := ""
		if i < len(attrs) && attrs[i] == '=' {
			i++
			for i < len(attrs) && isSpace(attrs[i]) {
				i++
			}
			if i < len(attrs) && (attrs[i] == '"' || attrs[i] == '\'') {
				q := attrs[i]
				end := strings.IndexByte(attrs[i+1:], q)
				if end < 0 {
					val = attrs[i+1:]
					i = len(attrs)
				} else {
					val = attrs[i+1 : i+1+end]
					i += end + 2
				}
			} else {
				vs := i
				for i < len(attrs) && !isSpace(attrs[i]) {
					i++
				}
				val = attrs[vs:i]
			}
		}
		if key != "" && strings.EqualFold(key, name) {
			return val, true
		}
	}
	return "", false
}
