package highlight

import "strings"

const (
	modeNone = iota
	modeBlock
	modeString
	modeHTMLComment
	modeTag
	modeFence
)

type lexer struct {
	l       *Lang
	s       string
	spans   []Span
	pos     int
	mode    int
	quote   byte
	cdepth  int
	triple  bool
	raw     bool
	dbl     bool
	hashes  int
	brace   int
	prev    byte
	prevKw  string
	cmdPos  bool
	pending Class
}

func newLexer(l *Lang, s string, st State) *lexer {
	return &lexer{
		l: l, s: s,
		mode:   int(st & 15),
		quote:  byte((st >> 4) & 0xff),
		cdepth: int(st >> 12 & 63),
		triple: st>>18&1 == 1,
		raw:    st>>19&1 == 1,
		dbl:    st>>20&1 == 1,
		hashes: int(st >> 21 & 3),
		brace:  int(st >> 23),
		cmdPos: l.has(fShell),
	}
}

func (x *lexer) encode() State {
	b := func(v bool) State {
		if v {
			return 1
		}
		return 0
	}
	st := State(x.mode&15) | State(x.quote)<<4 | State(max(0, min(x.cdepth, 63))&63)<<12 | b(x.triple)<<18 | b(x.raw)<<19 | b(x.dbl)<<20 | State(x.hashes&3)<<21 | State(max(0, min(x.brace, 511))&511)<<23
	return st
}

// add records s[from:to] as class c, filling any gap before it as plain
// text and merging with a neighbor of the same class.
func (x *lexer) add(c Class, from, to int) {
	if from > x.pos {
		x.push(Plain, x.s[x.pos:from])
	}
	if to > from {
		x.push(c, x.s[from:to])
	}
	x.pos = max(x.pos, to)
}

func (x *lexer) push(c Class, text string) {
	if n := len(x.spans); n > 0 && x.spans[n-1].Class == c {
		x.spans[n-1].Text += text
		return
	}
	x.spans = append(x.spans, Span{Text: text, Class: c})
}

func (x *lexer) finish() {
	if x.pos < len(x.s) {
		x.push(Plain, x.s[x.pos:])
		x.pos = len(x.s)
	}
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isAlpha(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func isUpper(c byte) bool { return c >= 'A' && c <= 'Z' }
func isIdentStart(c byte) bool {
	return isAlpha(c) || c == '_' || c >= 0x80
}
func isIdentByte(c byte) bool { return isIdentStart(c) || isDigit(c) }

func hasAt(s string, i int, p string) bool {
	return i+len(p) <= len(s) && s[i:i+len(p)] == p
}

func (x *lexer) run() { //nolint:gocognit // single-pass parser/transform shares cursor state across branches; extracting helpers would add indirection
	s, l := x.s, x.l
	i := 0
	switch x.mode {
	case modeBlock:
		i = x.blockEnd(0, 0)
	case modeString:
		i = x.stringEnd(0)
	}
	first := i == 0
	for i < len(s) {
		c := s[i]
		if c == ' ' {
			i++
			continue
		}
		if first {
			first = false
			if j := x.lineStart(i); j > i {
				i = j
				continue
			}
		}
		if p := x.lineComment(i); p {
			x.add(Comment, i, len(s))
			break
		}
		if l.open != "" && hasAt(s, i, l.open) {
			x.cdepth = 1
			i = x.blockEnd(i, i+len(l.open))
			x.after(false)
			continue
		}
		if j, ok := x.stringAt(i); ok {
			i = j
			x.after(false)
			continue
		}
		if isDigit(c) || c == '.' && i+1 < len(s) && isDigit(s[i+1]) && (i == 0 || !isIdentByte(s[i-1]) && s[i-1] != ')' && s[i-1] != ']' && s[i-1] != '.') {
			j := x.number(i)
			x.add(Number, i, j)
			i = j
			x.after(false)
			continue
		}
		if isIdentStart(c) || c == '$' && l.has(fDollarID) || c == '-' && l.has(fDash) && i+1 < len(s) && (isAlpha(s[i+1]) || s[i+1] == '-') {
			i = x.ident(i)
			continue
		}
		i = x.punct(i)
	}
	x.finish()
}

func (x *lexer) lineComment(i int) bool {
	for _, p := range x.l.lines {
		if hasAt(x.s, i, p) {
			if p == "#" && x.l.has(fHashStart) && i > 0 && x.s[i-1] != ' ' && x.s[i-1] != '\t' {
				continue
			}
			return true
		}
	}
	return false
}

// blockEnd consumes a block comment that starts at from and whose body
// starts at i, and returns where it ends: the end of the line when the
// comment stays open.
func (x *lexer) blockEnd(from, i int) int {
	s, l := x.s, x.l
	for j := i; j < len(s); j++ {
		switch {
		case l.nest && hasAt(s, j, l.open):
			x.cdepth++
			j += len(l.open) - 1
		case hasAt(s, j, l.close):
			x.cdepth--
			j += len(l.close) - 1
			if x.cdepth <= 0 {
				x.cdepth = 0
				x.mode = modeNone
				x.add(Comment, from, j+1)
				return j + 1
			}
		}
	}
	x.mode = modeBlock
	x.add(Comment, from, len(s))
	return len(s)
}

func (x *lexer) number(i int) int {
	s := x.s
	j := i
	hex := hasAt(s, i, "0x") || hasAt(s, i, "0X")
	for j < len(s) {
		ch := s[j]
		switch {
		case isDigit(ch) || ch == '_':
			j++
		case ch == '.' && j+1 < len(s) && isDigit(s[j+1]):
			j++
		case (ch == 'e' || ch == 'E') && !hex && j+2 < len(s) && (s[j+1] == '+' || s[j+1] == '-') && isDigit(s[j+2]):
			j += 2
		case isAlpha(ch):
			j++
		case ch == '%' && x.l.sp == spCSS:
			j++
		default:
			return j
		}
	}
	return j
}

// after updates what the next token may be once a non-identifier token has
// been consumed.
func (x *lexer) after(cmd bool) {
	x.cmdPos = cmd && x.l.has(fShell)
	x.pending = Plain
	x.prevKw = ""
	if x.pos > 0 {
		x.prev = x.s[x.pos-1]
	}
}

func (x *lexer) punct(i int) int { //nolint:gocognit // legacy state machine kept intact
	s, l := x.s, x.l
	c := s[i]
	switch {
	case c == '#' && i == firstNonSpace(s) && l.has(fPreproc):
		j := i + 1
		for j < len(s) && s[j] == ' ' {
			j++
		}
		k := j
		for k < len(s) && isAlpha(s[k]) {
			k++
		}
		x.add(Keyword, i, k)
		if w := s[j:k]; w == "include" || w == "import" {
			rest := strings.TrimLeft(s[k:], " ")
			st := k + len(s[k:]) - len(rest)
			if rest != "" && (rest[0] == '<') {
				if e := strings.IndexByte(rest, '>'); e > 0 {
					x.add(String, st, st+e+1)
					return st + e + 1
				}
			}
		}
		return k
	case c == '#' && l.has(fRustAttr) && i+1 < len(s) && (s[i+1] == '[' || hasAt(s, i+1, "![")):
		depth, j := 0, i+1
		for ; j < len(s); j++ {
			if s[j] == '[' {
				depth++
			} else if s[j] == ']' {
				if depth--; depth == 0 {
					j++
					break
				}
			}
		}
		x.add(Type, i, j)
		x.after(false)
		return j
	case c == '@' && l.has(fAt) && i+1 < len(s) && isIdentStart(s[i+1]):
		j := i + 1
		for j < len(s) && (isIdentByte(s[j]) || s[j] == '.') {
			j++
		}
		x.add(Type, i, j)
		x.after(false)
		return j
	case c == '@' && l.has(fRuby):
		j := i + 1
		for j < len(s) && (isIdentByte(s[j]) || s[j] == '@') {
			j++
		}
		x.add(Var, i, j)
		x.after(false)
		return j
	case c == '$' && (l.has(fShell) || l.has(fRuby) || l.sp == spMakefile):
		return x.dollar(i)
	case c == ':' && l.has(fRuby) && i+1 < len(s) && isIdentStart(s[i+1]) && (i == 0 || !isIdentByte(s[i-1]) && s[i-1] != ':'):
		j := i + 1
		for j < len(s) && isIdentByte(s[j]) {
			j++
		}
		x.add(Constant, i, j)
		x.after(false)
		return j
	case c == '-' && l.has(fShell) && (i == 0 || s[i-1] == ' ') && i+1 < len(s) && (isAlpha(s[i+1]) || s[i+1] == '-'):
		j := i + 1
		for j < len(s) && (isAlpha(s[j]) || isDigit(s[j]) || s[j] == '-' || s[j] == '_') {
			j++
		}
		x.add(Attr, i, j)
		x.after(false)
		return j
	case c == '/' && l.has(fRegex) && x.regexOK() && i+1 < len(s) && s[i+1] != '/' && s[i+1] != '*':
		if j := regexEnd(s, i); j > 0 {
			x.add(String, i, j)
			x.after(false)
			return j
		}
	case l.sp == spCSS:
		if j := x.cssPunct(i); j > i {
			return j
		}
	}
	x.after(c == '|' || c == '&' || c == ';' || c == '(' || c == '`')
	x.prev = c
	return i + 1
}

func firstNonSpace(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' {
			return i
		}
	}
	return len(s)
}

func (x *lexer) regexOK() bool {
	if x.prevKw == "return" || x.prevKw == "typeof" || x.prevKw == "case" {
		return true
	}
	return x.prev == 0 || strings.IndexByte("(,=:[!&|?{};", x.prev) >= 0
}

func regexEnd(s string, i int) int {
	inClass := false
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '/':
			if !inClass {
				j++
				for j < len(s) && isAlpha(s[j]) {
					j++
				}
				return j
			}
		}
	}
	return 0
}

// dollar colors a variable reference: $name, ${...}, $(...) in a makefile,
// and the one-character special parameters.
func (x *lexer) dollar(i int) int {
	s := x.s
	j := i + 1
	switch {
	case j >= len(s):
	case s[j] == '{' || s[j] == '(' && x.l.sp == spMakefile:
		closer := byte('}')
		if s[j] == '(' {
			closer = ')'
		}
		if e := strings.IndexByte(s[j:], closer); e > 0 {
			j += e + 1
		} else {
			j = len(s)
		}
	case isIdentStart(s[j]):
		for j < len(s) && isIdentByte(s[j]) {
			j++
		}
	case strings.IndexByte("?!#@*$0123456789<^%+", s[j]) >= 0 || s[j] == '-' && x.l.sp != spMakefile:
		j++
	default:
		x.after(false)
		return i + 1
	}
	x.add(Var, i, j)
	x.after(false)
	return j
}

func (x *lexer) ident(i int) int { //nolint:gocognit // single-pass parser/transform shares cursor state across branches; extracting helpers would add indirection
	s, l := x.s, x.l
	j := i + 1
	for j < len(s) {
		c := s[j]
		switch {
		case isIdentByte(c) || c == '$' && l.has(fDollarID):
			j++
			continue
		case (c == '-' || c == '.' || c == '/') && (l.has(fDash) && c == '-' || x.shellWord(c, j)):
			j++
			continue
		case (c == '?' || c == '!') && l.has(fRuby) && (j+1 >= len(s) || s[j+1] != '='):
			j++
		}
		break
	}
	word := s[i:j]
	if l.has(fPrefix) || l.has(fRustRaw) {
		if k, ok := x.prefixedString(i, j, word); ok {
			x.after(false)
			return k
		}
	}
	key := word
	if l.has(fFold) {
		key = strings.ToLower(word)
	}
	class := Plain
	kind, known := l.words[key]
	switch {
	case l.sp == spDockerfile && i == firstNonSpace(s) && known && kind == Keyword:
		class = Keyword
	case l.sp == spDockerfile && key == "as":
		class = Keyword
	case l.sp == spDockerfile && l.words[key] == Keyword:
	case x.pending != Plain:
		class = x.pending
	case known:
		class = kind
	case l.has(fMacro) && j < len(s) && s[j] == '!' && j+1 < len(s) && strings.IndexByte("([{", s[j+1]) >= 0:
		class = Func
		x.add(class, i, j+1)
		x.after(false)
		return j + 1
	case l.has(fShell) && x.cmdPos && j < len(s) && s[j] == '=':
		class = Var
	case l.has(fShell) && x.cmdPos:
		class = Func
	case l.sp == spCSS:
		class = x.cssIdent(i, j)
	case l.has(fCall) && nextByte(s, j) == '(':
		class = Func
	case l.has(fCapConst) && len(word) > 1 && isUpper(word[0]) && strings.ToUpper(word) == word:
		class = Constant
	case l.has(fCapType) && isUpper(word[0]) && len(word) > 1:
		class = Type
	}
	x.add(class, i, j)
	x.pos = max(x.pos, j)
	x.pending = Plain
	if known && kind == Keyword {
		if strings.Contains(" "+l.defFn+" ", " "+key+" ") {
			x.pending = Func
		} else if strings.Contains(" "+l.defTy+" ", " "+key+" ") {
			x.pending = Type
		}
	}
	cmd := false
	if l.has(fShell) && known && kind == Keyword {
		switch key {
		case "then", "do", "else", "elif", "if", "while", "until", "time", "!", "and", "or", "not":
			cmd = true
		}
	}
	x.cmdPos = cmd
	x.prevKw = key
	x.prev = s[j-1]
	return j
}

func (x *lexer) shellWord(c byte, j int) bool {
	if !x.l.has(fShell) {
		return false
	}
	return j+1 < len(x.s) && (isIdentByte(x.s[j+1]) || c == '/' && x.s[j+1] == '.')
}

func nextByte(s string, j int) byte {
	for j < len(s) && s[j] == ' ' {
		j++
	}
	if j < len(s) {
		return s[j]
	}
	return 0
}

// prefixedString handles a string that begins with a letter prefix, such as
// r"..." or b'...', and the hashes of a Rust raw string.
func (x *lexer) prefixedString(i, j int, word string) (int, bool) {
	s, l := x.s, x.l
	if j >= len(s) || len(word) > 3 {
		return 0, false
	}
	if l.has(fRustRaw) && (word == "r" || word == "br") && s[j] == '#' {
		k := j
		for k < len(s) && s[k] == '#' {
			k++
		}
		if k < len(s) && s[k] == '"' && k-j <= 3 {
			return x.stringFrom(i, k, true, k-j)
		}
		return 0, false
	}
	if s[j] != '"' && s[j] != '\'' && s[j] != '`' || strings.IndexByte(l.quotes, s[j]) < 0 {
		return 0, false
	}
	for k := 0; k < len(word); k++ {
		if strings.IndexByte("rRbBfFuU8cC", word[k]) < 0 {
			return 0, false
		}
	}
	return x.stringFrom(i, j, strings.ContainsAny(word, "rR"), 0)
}

func (x *lexer) stringAt(i int) (int, bool) {
	s, l := x.s, x.l
	c := s[i]
	if l.has(fCSharp) && (c == '@' || c == '$') {
		k := i
		verbatim := false
		for k < len(s) && (s[k] == '@' || s[k] == '$') {
			verbatim = verbatim || s[k] == '@'
			k++
		}
		if k < len(s) && s[k] == '"' {
			return x.stringFrom(i, k, verbatim, 0)
		}
		return 0, false
	}
	if strings.IndexByte(l.quotes, c) < 0 {
		return 0, false
	}
	if c == '\'' && l.has(fLifetime) && i+1 < len(s) && isIdentStart(s[i+1]) && (i+2 >= len(s) || s[i+2] != '\'') {
		j := i + 1
		for j < len(s) && isIdentByte(s[j]) {
			j++
		}
		x.add(Type, i, j)
		return j, true
	}
	return x.stringFrom(i, i, false, 0)
}

// stringFrom lexes a string that starts at start with its quote at q. It
// reports false for an unterminated single quote on one line, which is
// punctuation such as an apostrophe.
func (x *lexer) stringFrom(start, q int, raw bool, hashes int) (int, bool) {
	s, l := x.s, x.l
	c := s[q]
	triple := strings.IndexByte(l.triple, c) >= 0 && i3(s, q, c)
	open := q + 1
	if triple {
		open = q + 3
	}
	raw = raw || strings.IndexByte(l.noEsc, c) >= 0
	dbl := strings.IndexByte(l.dbl, c) >= 0 || raw && l.has(fCSharp)
	end, closed := scanString(s, open, c, triple, raw, hashes, dbl)
	if closed {
		x.addString(start, end)
		return end, true
	}
	if triple || strings.IndexByte(l.multi, c) >= 0 {
		x.mode, x.quote, x.triple, x.raw, x.dbl, x.hashes = modeString, c, triple, raw, dbl, hashes
		x.addString(start, len(s))
		return len(s), true
	}
	if c == '\'' {
		return 0, false
	}
	x.addString(start, len(s))
	return len(s), true
}

func i3(s string, i int, c byte) bool {
	return i+2 < len(s) && s[i+1] == c && s[i+2] == c
}

func (x *lexer) addString(from, to int) {
	class := String
	if x.l.has(fKeyColon) && x.mode == modeNone && nextByte(x.s, to) == ':' {
		class = Attr
	}
	x.add(class, from, to)
}

func scanString(s string, from int, q byte, triple, raw bool, hashes int, dbl bool) (int, bool) {
	for j := from; j < len(s); j++ {
		ch := s[j]
		if ch == '\\' && !raw {
			j++
			continue
		}
		if ch != q {
			continue
		}
		switch {
		case triple:
			if i3(s, j, q) {
				return j + 3, true
			}
		case hashes > 0:
			if j+hashes < len(s) && strings.Count(s[j+1:j+1+hashes], "#") == hashes {
				return j + 1 + hashes, true
			}
		case dbl && j+1 < len(s) && s[j+1] == q:
			j++
		default:
			return j + 1, true
		}
	}
	return len(s), false
}

// stringEnd continues a string that an earlier line left open.
func (x *lexer) stringEnd(i int) int {
	end, closed := scanString(x.s, i, x.quote, x.triple, x.raw, x.hashes, x.dbl)
	x.add(String, i, end)
	if closed {
		x.mode = modeNone
	}
	return end
}
