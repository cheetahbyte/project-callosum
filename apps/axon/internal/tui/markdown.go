package tui

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/rivo/uniseg"

	"github.com/cheetahbyte/axon/internal/highlight"
	"github.com/cheetahbyte/axon/internal/mermaid"
)

// maxChunk caps a buffered paragraph and a single line: anything longer is
// committed in pieces, so memory stays bounded by the current block.
const maxChunk = 64 << 10

// Markdown renders a streamed reply block by block. Prose is buffered until
// its paragraph or list item ends, so that emphasis can span line breaks,
// then parsed once, wrapped, and committed. It holds only the current
// paragraph, the rows of a table that has not ended, the open list levels,
// and whether it is inside a fenced code block; committed text is never
// parsed again.
type Markdown struct {
	width   int
	plain   bool
	noDraw  bool
	noLinks bool
	marks   bool
	images  *Images
	partial []byte
	fence   *fence
	table   []string
	para    paragraph
	list    []listLevel
	depth   int
	icode   indentedCode

	blank     bool
	blankText string
	started   bool
}

type fence struct {
	ch     byte
	n      int
	indent int
	depth  int
	prefix string
	lang   *highlight.Lang
	state  highlight.State

	draw    bool
	src     []string
	srcSize int
}

type paragraph struct {
	open   bool
	setext bool
	marker bool
	first  string
	cont   string
	text   []byte
	hard   bool
}

type listLevel struct {
	srcMarker int
	src       int
	indent    int
	width     int
}

type indentedCode struct {
	open   bool
	blanks int
}

// NewMarkdown returns a Markdown renderer for the given column width.
func NewMarkdown(width int) *Markdown { return &Markdown{width: width} }

// SetWidth sets the column width for subsequent rendering.
func (m *Markdown) SetWidth(width int) { m.width = width }

// SetHighlight turns syntax highlighting of fenced code on or off for the
// fences that open after the call. It is on by default.
func (m *Markdown) SetHighlight(on bool) { m.plain = !on }

// SetMermaid turns the drawing of mermaid fences on or off for the fences
// that open after the call. It is on by default; off shows the source.
func (m *Markdown) SetMermaid(on bool) { m.noDraw = !on }

// SetLinks turns hyperlinks on or off for the text rendered from now on.
func (m *Markdown) SetLinks(on bool) { m.noLinks = !on }

// SetImages draws paragraphs that are only a local image through im; nil,
// the default, shows them as text.
func (m *Markdown) SetImages(im *Images) { m.images = im }

// SetMarks makes the rows that wrap a paragraph or heading carry ContMark,
// so that the transcript knows them for one line of text.
func (m *Markdown) SetMarks(on bool) { m.marks = on }

func (m *Markdown) wrapped(body string, first, cont string) []string {
	var rows []string
	if first == "" && cont == "" && isPrintableASCII(body) {
		rows = wrapASCIIProse(body, m.width)
	} else {
		rows = wrapWords(body, m.width, first, cont)
	}
	if m.marks {
		MarkContinuations(rows)
	}
	return rows
}

func isPrintableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if !printableASCII(s[i]) {
			return false
		}
	}
	return true
}

// wrapASCIIProse wraps unstyled, unprefixed printable ASCII without building
// a token per cell. All other text goes through the grapheme-aware wrapper.
func wrapASCIIProse(s string, width int) []string {
	s = strings.TrimRight(s, " ")
	if width <= 0 || len(s) <= width {
		return []string{strings.Clone(s)}
	}
	// Copy each row so a retained row does not keep the whole block alive.
	var rows []string
	start, end := 0, 0
	for end < len(s) {
		word := end
		for s[word] == ' ' {
			word++
		}
		next := word
		for next < len(s) && s[next] != ' ' {
			next++
		}
		if next-start > width {
			if end > start {
				rows = append(rows, strings.Clone(s[start:end]))
			}
			start = word
			for next-start > width {
				rows = append(rows, strings.Clone(s[start:start+width]))
				start += width
			}
		}
		end = next
	}
	return append(rows, strings.Clone(s[start:end]))
}

func (m *Markdown) inline(s string) string { return inlineText(s, false, !m.noLinks) }

// Write returns the rendered lines that the fragment completed.
func (m *Markdown) Write(fragment string) []string {
	var out []string
	for {
		i := strings.IndexByte(fragment, '\n')
		if i < 0 {
			m.partial = append(m.partial, fragment...)
			for len(m.partial) >= maxChunk+utf8.UTFMax {
				cut := chunkEnd(m.partial)
				out = m.line(out, string(m.partial[:cut]))
				m.partial = append(m.partial[:0], m.partial[cut:]...)
			}
			return out
		}
		var line string
		if len(m.partial) > 0 {
			line = string(append(m.partial, fragment[:i]...))
			m.partial = m.partial[:0]
		} else {
			line = fragment[:i]
		}
		fragment = fragment[i+1:]
		out = m.feed(out, line)
	}
}

func (m *Markdown) feed(out []string, line string) []string {
	for len(line) >= maxChunk+utf8.UTFMax {
		cut := chunkEnd([]byte(line[:maxChunk+utf8.UTFMax]))
		out = m.line(out, line[:cut])
		line = line[cut:]
	}
	return m.line(out, strings.TrimSuffix(line, "\r"))
}

func chunkEnd(b []byte) int {
	cut := maxChunk
	for cut > 0 && !utf8.RuneStart(b[cut]) {
		cut--
	}
	return cut
}

// Pending renders the incomplete tail: the buffered paragraph, an unfinished
// table, and the partial last line.
func (m *Markdown) Pending() []string {
	c := m.snapshot()
	c.noDraw = true
	c.images = nil // a preview must not send the picture
	var out []string
	if len(m.partial) > 0 {
		out = c.line(out, strings.TrimSuffix(string(completeUTF8(m.partial)), "\r"))
	}
	return append(out, c.held()...)
}

func (m *Markdown) snapshot() *Markdown {
	c := *m
	c.para.text = slices.Clone(m.para.text)
	c.table = slices.Clone(m.table)
	c.list = slices.Clone(m.list)
	if m.fence != nil {
		f := *m.fence
		f.src = slices.Clone(m.fence.src)
		c.fence = &f
	}
	return &c
}

// held renders what has been read but not committed: a table and a
// paragraph.
func (m *Markdown) held() []string {
	var out []string
	if m.fence != nil && m.fence.draw {
		out = m.sourceRows(m.fence)
	}
	if len(m.table) > 0 {
		out = append(out, m.renderTable(m.table)...)
	}
	if m.para.open && (len(m.para.text) > 0 || m.para.marker) {
		out = append(out, m.renderPara(&m.para, "", "")...)
	}
	return out
}

// Flush ends the message: the partial line, the paragraph, and an unfinished
// table are rendered as complete, and the renderer is ready for the next
// message.
func (m *Markdown) Flush() []string {
	var out []string
	if len(m.partial) > 0 {
		line := string(m.partial)
		m.partial = m.partial[:0]
		out = m.feed(out, line)
	}
	out = m.endTable(out)
	out = m.endBlocks(out)
	out = m.endFence(out)
	m.list = nil
	m.depth = 0
	m.blank = false
	m.started = false
	return out
}

func (m *Markdown) emit(out []string, lines ...string) []string {
	if len(lines) == 0 {
		return out
	}
	m.blank = false
	m.started = true
	return append(out, lines...)
}

func (m *Markdown) emitBlank(out []string) []string {
	text := strings.TrimRight(m.bars(), " ")
	if !m.started || (m.blank && m.blankText == text) {
		return out
	}
	m.blank, m.blankText = true, text
	return append(out, text)
}

func (m *Markdown) bars() string {
	if m.depth == 0 {
		return ""
	}
	return strings.Repeat(styleDim+"│"+styleDimOff+" ", m.depth)
}

func (m *Markdown) line(out []string, raw string) []string { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	s := prepare(raw)
	if m.fence != nil {
		if rest, ok := stripQuotes(s, m.fence.depth); ok {
			return m.fenceLine(out, rest)
		}
		out = m.endFence(out)
	}
	if len(m.table) > 0 {
		if isTableLine(s) {
			m.table = append(m.table, s)
			return out
		}
		out = m.endTable(out)
	}
	depth, rest := quoteDepth(s)
	t := strings.TrimLeft(rest, " ")
	indent := len(rest) - len(t)
	if depth != m.depth {
		if m.para.open && depth < m.depth && t != "" && !m.interrupts(t, indent) {
			return m.addText(out, t)
		}
		out = m.endBlocks(out)
		m.list = nil
		m.depth = depth
	}
	if t == "" {
		if m.icode.open {
			m.icode.blanks++
			return out
		}
		return m.emitBlank(m.endBlocks(out))
	}
	if m.para.open && m.para.setext && indent < 4 {
		if level := setextLevel(t); level > 0 {
			return m.endSetext(out, level)
		}
	}
	rel := indent - m.baseCol(indent)
	if rel >= 4 {
		if m.para.open {
			return m.addText(out, t)
		}
		return m.codeLine(out, rest, indent, rel)
	}
	if m.icode.open {
		out = m.endBlocks(out)
	}
	if m.depth == 0 && isTableLine(s) {
		out = m.endBlocks(out)
		m.list = nil
		m.table = append(m.table, s)
		return out
	}
	if isRule(t) {
		out = m.endBlocks(out)
		prefix := m.place(indent)
		n := m.width - displayWidth(prefix)
		if m.width <= 0 || n > 80 {
			n = 80
		}
		return m.emit(out, prefix+styleDim+strings.Repeat("─", max(n, 3))+styleDimOff)
	}
	if level, text, ok := heading(t); ok {
		out = m.endBlocks(out)
		prefix := m.place(indent)
		return m.emit(out, m.headingRows(level, text, prefix)...)
	}
	if f := openFence(rest); f != nil {
		out = m.endBlocks(out)
		f.depth, f.prefix = m.depth, m.place(indent)
		info := strings.TrimSpace(strings.TrimLeft(t, string(f.ch)))
		if !m.plain {
			f.lang = highlight.Lookup(info)
		}
		f.draw = !m.noDraw && m.width > 0 && strings.EqualFold(firstField(info), "mermaid")
		m.fence = f
		return m.fenceLabel(out, info)
	}
	if marker, srcLen, text, ok := listItem(t); ok {
		out = m.endBlocks(out)
		return m.startItem(out, indent, marker, srcLen, text)
	}
	if m.para.open {
		return m.addText(out, t)
	}
	prefix := m.place(indent)
	m.para = paragraph{open: true, setext: len(m.list) == 0, first: prefix, cont: prefix}
	return m.addText(out, t)
}

// interrupts reports whether t starts a block that ends a paragraph.
func (m *Markdown) interrupts(t string, indent int) bool {
	if indent-m.baseCol(indent) >= 4 {
		return false
	}
	if _, _, _, ok := listItem(t); ok {
		return true
	}
	_, _, isHeading := heading(t)
	return isRule(t) || isHeading || openFence(t) != nil || (m.depth == 0 && isTableLine(t))
}

// baseCol is the source column that text at indent is measured from: where
// the content of the deepest open list item it can belong to starts.
func (m *Markdown) baseCol(indent int) int {
	for i := len(m.list) - 1; i >= 0; i-- {
		if m.list[i].src <= indent {
			return m.list[i].src
		}
	}
	return 0
}

// place closes the list levels that text at indent does not belong to and
// returns the prefix of its rows.
func (m *Markdown) place(indent int) string {
	for len(m.list) > 0 && m.list[len(m.list)-1].src > indent {
		m.list = m.list[:len(m.list)-1]
	}
	return m.bars() + spaces(m.listIndent())
}

func (m *Markdown) listIndent() int {
	if len(m.list) == 0 {
		return 0
	}
	top := m.list[len(m.list)-1]
	return top.indent + top.width
}

func (m *Markdown) startItem(out []string, indent int, marker string, srcLen int, text string) []string {
	for len(m.list) > 0 && m.list[len(m.list)-1].srcMarker >= indent {
		m.list = m.list[:len(m.list)-1]
	}
	bars := m.bars()
	w := displayWidth(marker)
	level := m.listIndent()
	if m.width > 0 {
		level = max(0, min(level, m.width-displayWidth(bars)-w-1))
	}
	m.list = append(m.list, listLevel{srcMarker: indent, src: indent + srcLen, indent: level, width: w})
	m.para = paragraph{
		open:   true,
		marker: true,
		first:  bars + spaces(level) + marker,
		cont:   bars + spaces(level+w),
	}
	return m.addText(out, text)
}

// addText appends a line to the open paragraph. A line that ends in two
// spaces or a backslash is followed by a hard break.
func (m *Markdown) addText(out []string, t string) []string {
	p := &m.para
	hard := false
	switch {
	case strings.HasSuffix(t, "  "):
		hard = true
	case strings.HasSuffix(t, "\\") && !strings.HasSuffix(t, "\\\\"):
		hard = true
		t = t[:len(t)-1]
	}
	t = strings.TrimRight(t, " ")
	if len(p.text)+len(t) > maxChunk && len(p.text) > 0 {
		out = m.emit(out, m.renderPara(p, "", "")...)
		p.text, p.hard, p.marker, p.first = nil, false, false, p.cont
		p.setext = false
	}
	if len(p.text) > 0 {
		if p.hard {
			p.text = append(p.text, '\n')
		} else {
			p.text = append(p.text, ' ')
		}
	}
	p.text = append(p.text, t...)
	p.hard = hard
	return out
}

func (m *Markdown) flushPara(out []string) []string {
	p := &m.para
	if !p.open {
		return out
	}
	if len(p.text) > 0 || p.marker {
		out = m.emit(out, m.renderPara(p, "", "")...)
	}
	m.para = paragraph{}
	return out
}

func (m *Markdown) endSetext(out []string, level int) []string {
	p := m.para
	m.para = paragraph{}
	on, off := headingStyle(level)
	return m.emit(out, m.renderPara(&p, on, off)...)
}

func (m *Markdown) endBlocks(out []string) []string {
	out = m.flushPara(out)
	if m.icode.open {
		blanks := m.icode.blanks
		m.icode = indentedCode{}
		if blanks > 0 {
			out = m.emitBlank(out)
		}
	}
	return out
}

func (m *Markdown) renderPara(p *paragraph, on, off string) []string {
	if rows := m.imageRows(p, on); rows != nil {
		return rows
	}
	body := m.inline(string(p.text))
	if on != "" {
		body = on + body + off
	}
	var rows []string
	for i, part := range splitHard(body) {
		first := p.cont
		if i == 0 {
			first = p.first
		}
		rows = append(rows, m.wrapped(part, first, p.cont)...)
	}
	return rows
}

// imageRows draws a paragraph that is only an image, or returns nil.
func (m *Markdown) imageRows(p *paragraph, on string) []string {
	t := strings.TrimSpace(string(p.text))
	if m.images == nil || on != "" || !strings.HasPrefix(t, "![") {
		return nil
	}
	_, dest, n := parseLink(t[1:], true)
	if n == 0 || n+1 != len(t) {
		return nil
	}
	rows := m.images.Rows(dest, m.width-displayWidth(p.first))
	for i := range rows {
		prefix := p.cont
		if i == 0 {
			prefix = p.first
		}
		rows[i] = prefix + rows[i]
	}
	return rows
}

// splitHard cuts rendered text at its hard breaks and repeats the styles
// that are open at each cut at the start of the next part.
func splitHard(body string) []string {
	parts := strings.Split(body, "\n")
	if len(parts) == 1 {
		return parts
	}
	var active sgrState
	for i, part := range parts {
		prefix := active.replay()
		scan(part, func(t token) {
			if t.kind == tokEsc {
				active.apply(t.s)
			}
		})
		parts[i] = prefix + part
	}
	return parts
}

func (m *Markdown) headingRows(level int, text, prefix string) []string {
	on, off := headingStyle(level)
	return m.wrapped(on+m.inline(text)+off, prefix, prefix)
}

func headingStyle(level int) (on, off string) {
	switch level {
	case 1:
		return "\x1b[1;4;35m", "\x1b[22;24;39m"
	case 2:
		return styleHeading, styleHeadingOff
	case 3:
		return "\x1b[1;34m", "\x1b[22;39m"
	case 4:
		return "\x1b[1;36m", "\x1b[22;39m"
	case 5:
		return styleBold, styleBoldOff
	}
	return "\x1b[3m", styleItalicOff
}

func (m *Markdown) fenceLabel(out []string, info string) []string {
	if info == "" {
		return out
	}
	return m.emit(out, m.fence.prefix+styleDim+info+styleDimOff)
}

func (m *Markdown) fenceLine(out []string, rest string) []string {
	f := m.fence
	if closesFence(rest, f) {
		return m.endFence(out)
	}
	text := stripIndent(rest, f.indent)
	if f.draw {
		f.src = append(f.src, text)
		f.srcSize += len(text) + 1
		if f.srcSize <= maxChunk {
			return out
		}
		out = m.emit(out, m.sourceRows(f)...)
		f.draw, f.src = false, nil
		return out
	}
	if f.lang != nil {
		text, f.state = f.lang.Highlight(text, f.state)
	}
	return m.emit(out, codeRow(f.prefix, text))
}

// endFence closes the open fence. A mermaid fence commits its drawing, or
// its source when the diagram cannot be drawn.
func (m *Markdown) endFence(out []string) []string {
	f := m.fence
	m.fence = nil
	if f == nil || !f.draw || len(f.src) == 0 {
		return out
	}
	if !m.noDraw {
		if rows, ok := m.drawing(f); ok {
			return m.emit(out, rows...)
		}
	}
	return m.emit(out, m.sourceRows(f)...)
}

func (m *Markdown) drawing(f *fence) ([]string, bool) {
	rows, ok := mermaid.Render(strings.Join(f.src, "\n"), m.width-displayWidth(f.prefix)-2)
	if !ok {
		return nil, false
	}
	for i, row := range rows {
		rows[i] = codeRow(f.prefix, row)
	}
	return rows, true
}

// sourceRows renders the collected lines of a fence as code.
func (m *Markdown) sourceRows(f *fence) []string {
	rows := make([]string, len(f.src))
	var st highlight.State
	for i, text := range f.src {
		if f.lang != nil {
			text, st = f.lang.Highlight(text, st)
		}
		rows[i] = codeRow(f.prefix, text)
	}
	return rows
}

func firstField(s string) string {
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}
	return ""
}

func codeRow(prefix, text string) string {
	if text == "" {
		return strings.TrimRight(prefix, " ")
	}
	return prefix + "  " + text
}

func (m *Markdown) codeLine(out []string, rest string, indent, rel int) []string {
	prefix := m.place(indent)
	if m.icode.open {
		for range m.icode.blanks {
			out = m.emit(out, codeRow(prefix, ""))
		}
	}
	m.icode = indentedCode{open: true}
	return m.emit(out, codeRow(prefix, stripIndent(rest, indent-rel+4)))
}

// prepare makes model text safe to print and replaces tabs with spaces, so
// that every later width computation sees what the terminal will show.
func prepare(raw string) string {
	s := Sanitize(raw)
	if !strings.Contains(s, "\t") {
		return s
	}
	var b strings.Builder
	col := 0
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		if g.Str() == "\t" {
			n := 4 - col%4
			b.WriteString(spaces(n))
			col += n
			continue
		}
		b.WriteString(g.Str())
		col += g.Width()
	}
	return b.String()
}

func completeUTF8(b []byte) []byte {
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if !utf8.FullRune(b[i:]) {
				return b[:i]
			}
			break
		}
	}
	return b
}

func stripIndent(s string, n int) string {
	i := 0
	for i < n && i < len(s) && s[i] == ' ' {
		i++
	}
	return s[i:]
}

// quoteDepth strips the block quote markers from the start of s and returns
// how many there were.
func quoteDepth(s string) (int, string) {
	n := 0
	for {
		rest, ok := stripQuotes(s, 1)
		if !ok {
			return n, s
		}
		n++
		s = rest
	}
}

// stripQuotes removes n block quote markers from s, reporting false when it
// has fewer.
func stripQuotes(s string, n int) (string, bool) {
	for range n {
		t := strings.TrimLeft(s, " ")
		if len(s)-len(t) >= 4 || !strings.HasPrefix(t, ">") {
			return s, false
		}
		s = strings.TrimPrefix(t[1:], " ")
	}
	return s, true
}

func openFence(s string) *fence {
	t := strings.TrimLeft(s, " ")
	if len(s)-len(t) >= 4 || len(t) < 3 || (t[0] != '`' && t[0] != '~') {
		return nil
	}
	n := 0
	for n < len(t) && t[n] == t[0] {
		n++
	}
	if n < 3 || (t[0] == '`' && strings.Contains(t[n:], "`")) {
		return nil
	}
	return &fence{ch: t[0], n: n, indent: len(s) - len(t)}
}

func closesFence(s string, f *fence) bool {
	t := strings.TrimSpace(s)
	return len(t) >= f.n && strings.Count(t, string(f.ch)) == len(t)
}

func isTableLine(s string) bool {
	t := strings.TrimLeft(s, " ")
	return len(s)-len(t) < 4 && strings.HasPrefix(t, "|")
}

func isRule(t string) bool {
	t = strings.TrimRight(t, " ")
	if len(t) < 3 || (t[0] != '-' && t[0] != '*' && t[0] != '_') {
		return false
	}
	n := 0
	for i := 0; i < len(t); i++ {
		switch t[i] {
		case t[0]:
			n++
		case ' ':
		default:
			return false
		}
	}
	return n >= 3
}

func setextLevel(t string) int {
	t = strings.TrimRight(t, " ")
	if len(t) < 3 {
		return 0
	}
	switch {
	case strings.Count(t, "=") == len(t):
		return 1
	case strings.Count(t, "-") == len(t):
		return 2
	}
	return 0
}

func heading(t string) (level int, text string, ok bool) {
	n := 0
	for n < len(t) && t[n] == '#' {
		n++
	}
	if n == 0 || n > 6 || (n < len(t) && t[n] != ' ') {
		return 0, "", false
	}
	text = strings.TrimSpace(t[n:])
	if trimmed := strings.TrimRight(text, "#"); trimmed == "" || strings.HasSuffix(trimmed, " ") {
		text = strings.TrimSpace(trimmed)
	}
	return n, text, true
}

// listItem recognizes a list marker followed by a space. srcLen is the
// width of the marker and the spaces after it in the source, which is the
// indentation that continues the item.
func listItem(t string) (marker string, srcLen int, text string, ok bool) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	var rest string
	switch {
	case len(t) >= 2 && (t[0] == '-' || t[0] == '*' || t[0] == '+') && t[1] == ' ':
		marker, srcLen, rest = "• ", 1, t[1:]
	default:
		n := 0
		for n < len(t) && n < 9 && t[n] >= '0' && t[n] <= '9' {
			n++
		}
		if n == 0 || n+1 >= len(t) || (t[n] != '.' && t[n] != ')') || t[n+1] != ' ' {
			return "", 0, "", false
		}
		marker, srcLen, rest = t[:n+1]+" ", n+1, t[n+1:]
	}
	text = strings.TrimLeft(rest, " ")
	gap := len(rest) - len(text)
	if gap > 4 || text == "" {
		gap = 1
	}
	srcLen += gap
	if marker == "• " {
		for _, box := range [...]struct{ src, shown string }{{"[ ]", "☐ "}, {"[x]", "☑ "}, {"[X]", "☑ "}} {
			if text == box.src || strings.HasPrefix(text, box.src+" ") {
				marker, text = box.shown, strings.TrimLeft(text[3:], " ")
				break
			}
		}
	}
	return marker, srcLen, text, true
}
