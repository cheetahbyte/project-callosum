// Package web implements tools for web search and page retrieval.
package web

import (
	"html"
	"net/url"
	"regexp"
	"strings"
	"sync"
)

var removedTags = map[string]bool{
	"script": true, "style": true, "noscript": true, "svg": true, "nav": true, "header": true, "footer": true,
	"aside": true, "form": true, "iframe": true, "template": true, "button": true, "select": true, "dialog": true,
	"textarea": true,
}

var blockTags = map[string]bool{
	"p": true, "div": true, "section": true, "article": true, "main": true, "ul": true, "ol": true,
	"blockquote": true, "figure": true, "details": true, "summary": true, "dl": true, "dt": true, "dd": true, "hr": true,
}

const maxInlineDepth = 32

var languageClass = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`\blanguage-([\w+-]+)`) })

func decode(s string) string {
	if strings.IndexByte(s, '&') >= 0 {
		s = html.UnescapeString(s)
	}
	return strings.ReplaceAll(s, " ", " ")
}

func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }

func stripTags(s string) string {
	var b strings.Builder
	for {
		i := strings.IndexByte(s, '<')
		if i < 0 {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:i])
		j := strings.IndexByte(s[i:], '>')
		if j < 0 {
			break
		}
		s = s[i+j+1:]
	}
	return collapse(decode(b.String()))
}

// HTMLToMarkdown returns the page title and its readable text as Markdown.
func HTMLToMarkdown(page, baseURL string) (title, markdown string) {
	toks, title := filterTokens(page)
	toks = selectRegion(toks)
	base, _ := url.Parse(baseURL)
	r := &renderer{base: base}
	r.render(toks)
	return title, strings.TrimSpace(r.out.String())
}

// filterTokens drops chrome elements with their content, tracking nesting by
// name, and returns the title text.
func filterTokens(page string) ([]token, string) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	l := &lexer{s: page}
	var toks []token
	var title string
	var skip string
	depth := 0
	for {
		t, ok := l.next()
		if !ok {
			break
		}
		if t.kind == tokStart && rawTextTags[t.name] {
			raw := l.rawText(t.name)
			switch {
			case skip != "":
			case t.name == "title":
				if title == "" {
					title = stripTags(raw)
				}
			default:
				skip, depth = t.name, 1
			}
			continue
		}
		if skip != "" {
			switch {
			case t.kind == tokStart && t.name == skip && !t.self:
				depth++
			case t.kind == tokEnd && t.name == skip:
				depth--
				if depth == 0 {
					skip = ""
				}
			}
			continue
		}
		if t.kind == tokStart && removedTags[t.name] {
			if !t.self {
				skip, depth = t.name, 1
			}
			continue
		}
		if t.kind == tokText && t.text == "" {
			continue
		}
		toks = append(toks, t)
	}
	return toks, title
}

// selectRegion keeps the content of the first main, else article, else body.
func selectRegion(toks []token) []token {
	for _, name := range []string{"main", "article", "body"} {
		first := -1
		for i, t := range toks {
			if t.kind == tokStart && t.name == name {
				first = i
				break
			}
		}
		if first < 0 {
			continue
		}
		last := len(toks)
		for i := len(toks) - 1; i > first; i-- {
			if toks[i].kind == tokEnd && toks[i].name == name {
				last = i
				break
			}
		}
		return toks[first+1 : last]
	}
	return toks
}

type renderer struct {
	base       *url.URL
	out        strings.Builder
	pend       int // newlines owed before the next word
	space      bool
	marks      []string
	bold, ital int
}

func (r *renderer) breakLine(n int) { r.pend = min(r.pend+n, 2) }

func (r *renderer) atom(s string, withMarks bool) {
	if r.out.Len() > 0 {
		if r.pend > 0 {
			r.out.WriteString(strings.Repeat("\n", r.pend))
		} else if r.space {
			r.out.WriteByte(' ')
		}
	}
	r.pend, r.space = 0, false
	if withMarks {
		for _, m := range r.marks {
			r.out.WriteString(m)
		}
		r.marks = r.marks[:0]
	}
	r.out.WriteString(s)
}

func (r *renderer) block(s string) {
	r.pend = 2
	r.atom(s, false)
	r.pend = 2
}

func (r *renderer) text(raw string) {
	s := decode(raw)
	for i := 0; i < len(s); {
		switch c := s[i]; c {
		case '\n':
			r.breakLine(1)
			r.space = false
			i++
		case ' ', '\t', '\r', '\f':
			r.space = true
			i++
		default:
			j := i
			for j < len(s) && !isSpace(s[j]) {
				j++
			}
			r.atom(s[i:j], true)
			i = j
		}
	}
}

func (r *renderer) mark(m string, depth *int, open bool) {
	if open {
		if *depth < maxInlineDepth {
			*depth++
			r.marks = append(r.marks, m)
		}
		return
	}
	if *depth == 0 {
		return
	}
	*depth--
	if n := len(r.marks); n > 0 && r.marks[n-1] == m {
		r.marks = r.marks[:n-1]
		return
	}
	r.out.WriteString(m)
}

func (r *renderer) resolve(href string) (string, bool) {
	href = strings.TrimSpace(decode(href))
	if href == "" || strings.HasPrefix(href, "#") || r.base == nil {
		return "", false
	}
	u, err := r.base.Parse(href)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	return u.String(), true
}

func (r *renderer) render(toks []token) {
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		switch t.kind {
		case tokText:
			r.text(t.text)
		case tokEnd:
			r.end(t.name)
		case tokStart:
			i = r.start(toks, i)
		}
	}
}

func (r *renderer) end(name string) {
	switch {
	case name == "b" || name == "strong":
		r.mark("**", &r.bold, false)
	case name == "em" || name == "i":
		r.mark("*", &r.ital, false)
	case blockTags[name]:
		r.breakLine(2)
	}
}

func isHeading(name string) bool {
	return len(name) == 2 && name[0] == 'h' && name[1] >= '1' && name[1] <= '6'
}

// start handles a start tag at toks[i] and returns the index of the last
// token it consumed.
func (r *renderer) start(toks []token, i int) int {
	t := toks[i]
	switch {
	case t.name == "br":
		r.breakLine(1)
	case t.name == "li":
		r.breakLine(1)
		r.atom("-", false)
		r.space = true
	case t.name == "b" || t.name == "strong":
		r.mark("**", &r.bold, true)
	case t.name == "em" || t.name == "i":
		r.mark("*", &r.ital, true)
	case blockTags[t.name]:
		r.breakLine(2)
	case isHeading(t.name):
		return r.heading(toks, i)
	case t.name == "a":
		return r.link(toks, i)
	case t.name == "pre":
		return r.pre(toks, i)
	case t.name == "code":
		return r.code(toks, i)
	case t.name == "table":
		return r.table(toks, i)
	}
	return i
}

func (r *renderer) heading(toks []token, i int) int {
	name := toks[i].name
	var b strings.Builder
	j := i + 1
	for ; j < len(toks); j++ {
		t := toks[j]
		if t.kind == tokEnd && t.name == name {
			break
		}
		if t.kind == tokStart && (isHeading(t.name) || blockTags[t.name]) {
			j--
			break
		}
		if t.kind == tokText {
			b.WriteString(t.text)
		}
	}
	if text := collapse(decode(b.String())); text != "" {
		r.block(strings.Repeat("#", int(name[1]-'0')) + " " + text)
	}
	return min(j, len(toks)-1)
}

func (r *renderer) link(toks []token, i int) int {
	var b strings.Builder
	j := i + 1
	for ; j < len(toks); j++ {
		t := toks[j]
		if t.kind == tokStart && t.name == "a" {
			j--
			break
		}
		if t.kind == tokEnd && t.name == "a" {
			break
		}
		if t.kind == tokText {
			b.WriteString(t.text)
		}
	}
	end := min(j, len(toks)-1)
	label := collapse(decode(b.String()))
	if label == "" {
		return end
	}
	href, _ := attr(toks[i].attrs, "href")
	if u, ok := r.resolve(href); ok {
		r.atom("["+label+"]("+u+")", true)
	} else {
		r.text(b.String())
	}
	return end
}

func (r *renderer) code(toks []token, i int) int {
	var b strings.Builder
	j := i + 1
	for ; j < len(toks); j++ {
		t := toks[j]
		if t.kind == tokEnd && t.name == "code" {
			break
		}
		if t.kind == tokStart && (t.name == "code" || t.name == "pre" || blockTags[t.name]) {
			j--
			break
		}
		if t.kind == tokText {
			b.WriteString(t.text)
		}
	}
	if s := decode(b.String()); s != "" {
		r.atom("`"+s+"`", true)
	}
	return min(j, len(toks)-1)
}

func (r *renderer) pre(toks []token, i int) int { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	var b strings.Builder
	lang := ""
	if class, ok := attr(toks[i].attrs, "class"); ok {
		if m := languageClass().FindStringSubmatch(class); m != nil {
			lang = m[1]
		}
	}
	j := i + 1
	for ; j < len(toks); j++ {
		t := toks[j]
		if t.kind == tokEnd && t.name == "pre" {
			break
		}
		switch t.kind {
		case tokText:
			b.WriteString(t.text)
		case tokStart:
			if lang == "" {
				if class, ok := attr(t.attrs, "class"); ok {
					if m := languageClass().FindStringSubmatch(class); m != nil {
						lang = m[1]
					}
				}
			}
		case tokEnd:
			// Tokens other than text and start tags are ignored.
		}
	}
	code := strings.TrimRight(decode(b.String()), "\n")
	if strings.TrimSpace(code) != "" {
		r.block("```" + lang + "\n" + code + "\n```")
	}
	return min(j, len(toks)-1)
}

func (r *renderer) table(toks []token, i int) int {
	var rows [][]string
	var row []string
	var cell strings.Builder
	inCell := false
	closeCell := func() {
		if inCell {
			row = append(row, strings.ReplaceAll(collapse(decode(cell.String())), "|", `\|`))
			cell.Reset()
			inCell = false
		}
	}
	closeRow := func() {
		closeCell()
		if len(row) > 0 {
			rows = append(rows, row)
		}
		row = nil
	}
	j := i + 1
loop:
	for ; j < len(toks); j++ {
		t := toks[j]
		switch {
		case t.kind == tokEnd && t.name == "table":
			break loop
		case t.kind == tokStart && t.name == "tr", t.kind == tokEnd && t.name == "tr":
			closeRow()
		case t.kind == tokStart && (t.name == "td" || t.name == "th"):
			closeCell()
			inCell = true
		case t.kind == tokEnd && (t.name == "td" || t.name == "th"):
			closeCell()
		case t.kind == tokText && inCell:
			cell.WriteString(t.text)
		}
	}
	closeRow()
	if len(rows) > 0 {
		lines := make([]string, 0, len(rows)+1)
		for _, cells := range rows {
			lines = append(lines, "| "+strings.Join(cells, " | ")+" |")
		}
		sep := "|" + strings.Repeat(" --- |", len(rows[0]))
		lines = append(lines[:1], append([]string{sep}, lines[1:]...)...)
		r.block(strings.Join(lines, "\n"))
	}
	return min(j, len(toks)-1)
}
