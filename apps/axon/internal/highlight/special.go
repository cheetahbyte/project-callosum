package highlight

import "strings"

func diffLine(line string) []Span {
	class := Plain
	switch {
	case strings.HasPrefix(line, "+++ ") || strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "diff ") ||
		strings.HasPrefix(line, "index ") || strings.HasPrefix(line, "new file") || strings.HasPrefix(line, "deleted file") ||
		strings.HasPrefix(line, "rename ") || strings.HasPrefix(line, "similarity "):
		class = Header
	case strings.HasPrefix(line, "@@"):
		class = Hunk
	case strings.HasPrefix(line, "+"):
		class = Add
	case strings.HasPrefix(line, "-"):
		class = Del
	case strings.HasPrefix(line, "\\"):
		class = Comment
	}
	return []Span{{Text: line, Class: class}}
}

// markdownLine colors headings, list markers, quotes, code spans, and
// links, and leaves the inside of a fenced block plain.
func markdownLine(line string, st State) ([]Span, State) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	x := &lexer{s: line}
	t := strings.TrimLeft(line, " ")
	indent := len(line) - len(t)
	if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
		x.add(Comment, 0, len(line))
		if st&15 == modeFence {
			return x.spans, 0
		}
		return x.spans, modeFence
	}
	if st&15 == modeFence {
		x.add(Plain, 0, len(line))
		return x.spans, st
	}
	i := indent
	switch {
	case strings.HasPrefix(t, "#"):
		n := 0
		for n < len(t) && t[n] == '#' {
			n++
		}
		if n <= 6 && (n == len(t) || t[n] == ' ') {
			x.add(Keyword, 0, len(line))
			return x.spans, 0
		}
	case strings.HasPrefix(t, ">"):
		x.add(Comment, 0, len(line))
		return x.spans, 0
	case len(t) >= 2 && strings.IndexByte("-*+", t[0]) >= 0 && t[1] == ' ':
		x.add(Keyword, i, i+1)
		i++
	default:
		n := 0
		for n < len(t) && isDigit(t[n]) {
			n++
		}
		if n > 0 && n+1 < len(t) && (t[n] == '.' || t[n] == ')') && t[n+1] == ' ' {
			x.add(Keyword, i, i+n+1)
			i += n + 1
		}
	}
	for i < len(line) {
		switch c := line[i]; c {
		case '`':
			n := 1
			for i+n < len(line) && line[i+n] == '`' {
				n++
			}
			if e := strings.Index(line[i+n:], line[i:i+n]); e >= 0 {
				x.add(String, i, i+n+e+n)
				i += n + e + n
				continue
			}
			i += n
		case '[':
			if e := strings.Index(line[i:], "]("); e > 0 {
				if p := strings.IndexByte(line[i+e:], ')'); p > 0 {
					x.add(Type, i, i+e+1)
					x.add(Comment, i+e+1, i+e+p+1)
					i += e + p + 1
					continue
				}
			}
			i++
		default:
			i++
		}
	}
	x.finish()
	return x.spans, 0
}

// htmlLine colors tags, attributes, comments, and entities.
func htmlLine(line string, st State) ([]Span, State) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	x := &lexer{s: line}
	mode := int(st & 15)
	i := 0
	for i < len(line) {
		switch mode {
		case modeHTMLComment:
			end := strings.Index(line[i:], "-->")
			if end < 0 {
				x.add(Comment, i, len(line))
				x.finish()
				return x.spans, State(modeHTMLComment)
			}
			x.add(Comment, i, i+end+3)
			i += end + 3
			mode = modeNone
		case modeTag:
			i, mode = htmlAttrs(x, i)
		default:
			c := line[i]
			switch {
			case hasAt(line, i, "<!--"):
				mode = modeHTMLComment
				x.add(Comment, i, i+4)
				i += 4
			case c == '<' && i+1 < len(line) && (line[i+1] == '!' || line[i+1] == '?'):
				end := strings.IndexByte(line[i:], '>')
				if end < 0 {
					end = len(line) - i - 1
				}
				x.add(Keyword, i, i+end+1)
				i += end + 1
			case c == '<' && i+1 < len(line) && (isAlpha(line[i+1]) || line[i+1] == '/'):
				j := i + 1
				if line[j] == '/' {
					j++
				}
				k := j
				for k < len(line) && (isIdentByte(line[k]) || line[k] == '-' || line[k] == ':' || line[k] == '.') {
					k++
				}
				x.add(Tag, j, k)
				i, mode = htmlAttrs(x, k)
				if mode == modeNone {
					i = max(i, k)
				}
			case c == '&':
				if e := strings.IndexByte(line[i:], ';'); e > 1 && e < 10 && !strings.ContainsAny(line[i:i+e], " <") {
					x.add(Constant, i, i+e+1)
					i += e + 1
				} else {
					i++
				}
			default:
				i++
			}
		}
	}
	x.finish()
	return x.spans, State(mode)
}

// htmlAttrs lexes the attributes of an open tag from i and returns where it
// stopped and whether the tag is still open at the end of the line.
func htmlAttrs(x *lexer, i int) (int, int) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	s := x.s
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '=':
			i++
		case c == '>':
			return i + 1, modeNone
		case c == '/' && i+1 < len(s) && s[i+1] == '>':
			return i + 2, modeNone
		case c == '"' || c == '\'':
			end := strings.IndexByte(s[i+1:], c)
			if end < 0 {
				x.add(String, i, len(s))
				return len(s), modeTag
			}
			x.add(String, i, i+end+2)
			i += end + 2
		default:
			j := i
			for j < len(s) && s[j] != ' ' && s[j] != '=' && s[j] != '>' && s[j] != '"' && s[j] != '\'' && (s[j] != '/' || j+1 >= len(s) || s[j+1] != '>') {
				j++
			}
			if j == i {
				j++
			}
			class := Attr
			if i > 0 && s[i-1] == '=' {
				class = String
			}
			x.add(class, i, j)
			i = j
		}
	}
	return len(s), modeTag
}

// lineStart handles what only the first token of a line can be: YAML and
// TOML keys and sections, makefile targets and assignments.
func (x *lexer) lineStart(i int) int { //nolint:gocognit // legacy state machine kept intact
	s := x.s
	switch x.l.sp {
	case spYAML:
		j := i
		for j+1 < len(s) && s[j] == '-' && s[j+1] == ' ' {
			j += 2
			for j < len(s) && s[j] == ' ' {
				j++
			}
		}
		if hasAt(s, i, "---") && len(strings.TrimSpace(s)) == 3 {
			x.add(Keyword, i, i+3)
			return i + 3
		}
		if j < len(s) && strings.IndexByte("#'\"{}[]&*!|>%@`,", s[j]) < 0 {
			for k := j; k < len(s); k++ {
				if s[k] == '#' && k > 0 && s[k-1] == ' ' {
					break
				}
				if s[k] == ':' && (k+1 == len(s) || s[k+1] == ' ') {
					x.add(Attr, j, k)
					return k
				}
			}
		}
		return j
	case spTOML:
		if s[i] == '[' {
			end := strings.LastIndexByte(s, ']')
			if end > i {
				x.add(Keyword, i, end+1)
				return end + 1
			}
		}
		k := i
		for k < len(s) && (isIdentByte(s[k]) || s[k] == '.' || s[k] == '-') {
			k++
		}
		if k > i && nextByte(s, k) == '=' {
			x.add(Attr, i, k)
			return k
		}
	case spMakefile:
		if i != 0 {
			return i
		}
		k := i
		for k < len(s) && s[k] != ':' && s[k] != '=' && s[k] != '#' {
			k++
		}
		if k >= len(s) || k == i {
			return i
		}
		name := strings.TrimRight(s[i:k], " ")
		switch {
		case s[k] == ':' && k+1 < len(s) && s[k+1] == '=' || s[k] == '=':
			x.add(Attr, i, i+len(name))
			x.cmdPos = false
			return i + len(name)
		case s[k] == ':' && (k+1 == len(s) || s[k+1] != '='):
			if _, ok := x.l.words[name]; !ok {
				x.add(Func, i, i+len(name))
				x.cmdPos = false
				return i + len(name)
			}
		}
	case spNone, spJSON, spHTML, spCSS, spMarkdown, spDiff, spDockerfile:
		// Other languages have no line-start rule.
	}
	return i
}

func (x *lexer) cssSelector(i int) bool {
	return x.brace == 0 || strings.Contains(x.s[i:], "{")
}

func (x *lexer) cssPunct(i int) int { //nolint:gocognit // single-pass parser/transform shares cursor state across branches; extracting helpers would add indirection
	s := x.s
	c := s[i]
	switch {
	case c == '{':
		x.brace++
	case c == '}':
		x.brace = max(0, x.brace-1)
	case c == '#' || c == '.' && i+1 < len(s) && isIdentStart(s[i+1]):
		j := i + 1
		for j < len(s) && (isIdentByte(s[j]) || s[j] == '-') {
			j++
		}
		word := s[i+1 : j]
		switch {
		case c == '#' && x.brace > 0 && isHexColor(word):
			x.add(Number, i, j)
		case x.cssSelector(i) && j > i+1:
			x.add(Type, i, j)
		default:
			return i
		}
		x.after(false)
		return j
	case c == ':' && x.cssSelector(i) && i+1 < len(s) && (isIdentStart(s[i+1]) || s[i+1] == ':'):
		j := i + 1
		for j < len(s) && (isIdentByte(s[j]) || s[j] == '-' || s[j] == ':') {
			j++
		}
		x.add(Attr, i, j)
		x.after(false)
		return j
	case c == '@' && i+1 < len(s) && isAlpha(s[i+1]):
		j := i + 1
		for j < len(s) && (isIdentByte(s[j]) || s[j] == '-') {
			j++
		}
		x.add(Keyword, i, j)
		x.after(false)
		return j
	case c == '!' && hasAt(s, i, "!important"):
		x.add(Keyword, i, i+10)
		x.after(false)
		return i + 10
	}
	return i
}

func isHexColor(w string) bool {
	if len(w) != 3 && len(w) != 4 && len(w) != 6 && len(w) != 8 {
		return false
	}
	for i := 0; i < len(w); i++ {
		if !isDigit(w[i]) && (w[i] < 'a' || w[i] > 'f') && (w[i] < 'A' || w[i] > 'F') {
			return false
		}
	}
	return true
}

func (x *lexer) cssIdent(i, j int) Class {
	s := x.s
	word := s[i:j]
	switch {
	case strings.HasPrefix(word, "--"):
		return Var
	case nextByte(s, j) == ':' && (x.brace > 0 && !strings.Contains(s[j:], "{") || x.prev == '(') && !hasAt(s, j, "::"):
		return Attr
	case nextByte(s, j) == '(':
		return Func
	case x.cssSelector(i):
		return Tag
	}
	return Plain
}
