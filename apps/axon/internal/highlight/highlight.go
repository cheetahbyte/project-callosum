// Package highlight colors source code one line at a time with the
// terminal's ANSI palette. It is a lexer, not a parser: it recognizes
// comments, strings, numbers, keywords, types, constants, and the names of
// functions, and carries what a line leaves open (a block comment, a
// multi-line string) into the next call.
package highlight

import (
	"path"
	"strings"
	"sync"
)

// Class identifies the syntax category of a highlighted span.
type Class uint8

// These classes distinguish plain text from highlighted syntax.
const (
	Plain Class = iota
	Comment
	String
	Number
	Keyword
	Type
	Constant
	Func
	Attr
	Var
	Tag
	Add
	Del
	Hunk
	Header
)

// State is what a line leaves open for the next one. The zero value is the
// start of a file.
type State uint32

// Span is a run of text with a single syntax class.
type Span struct {
	Text  string
	Class Class
}

type special uint8

const (
	spNone special = iota
	spJSON
	spYAML
	spTOML
	spHTML
	spCSS
	spMarkdown
	spDiff
	spDockerfile
	spMakefile
)

const (
	fCapType   = 1 << iota // Capitalized identifiers are types
	fCapConst              // ALL_CAPS identifiers are constants
	fCall                  // an identifier before "(" is a function
	fRegex                 // "/" can start a regular expression
	fPreproc               // "#directive" at the start of a line
	fAt                    // "@name" is an annotation
	fDollarID              // "$" is an identifier character
	fShell                 // shell words, options, and variables
	fHashStart             // "#" starts a comment only after a space
	fPrefix                // string prefixes such as r"" and f""
	fLifetime              // 'a is a lifetime, not a character
	fMacro                 // name! is a macro call
	fRustAttr              // #[attribute]
	fRustRaw               // r#"raw"#
	fCSharp                // @"verbatim" and $"interpolated"
	fRuby                  // :symbols, @ivars, name?
	fDash                  // "-" is an identifier character
	fKeyColon              // a string before ":" is a key
	fFold                  // keywords ignore case
)

// Lang describes one language for the shared lexer.
type Lang struct {
	line   string // line comment starters, space separated
	block  string // "open close" of a block comment
	nest   bool
	quotes string
	multi  string // quotes whose strings can span lines
	triple string // quotes that also form triple-quoted strings
	noEsc  string // quotes without backslash escapes
	dbl    string // quotes escaped by doubling
	kw     string
	ty     string
	cn     string
	defFn  string // keywords that introduce a function name
	defTy  string // keywords that introduce a type name
	flags  uint32
	sp     special

	once  sync.Once
	words map[string]Class
	lines []string
	open  string
	close string
}

func (l *Lang) init() {
	l.once.Do(func() {
		l.words = make(map[string]Class, 64)
		add := func(list string, c Class) {
			for _, w := range strings.Fields(list) {
				if l.flags&fFold != 0 {
					w = strings.ToLower(w)
				}
				l.words[w] = c
			}
		}
		add(l.ty, Type)
		add(l.cn, Constant)
		add(l.kw, Keyword)
		l.lines = strings.Fields(l.line)
		if b := strings.Fields(l.block); len(b) == 2 {
			l.open, l.close = b[0], b[1]
		}
	})
}

func (l *Lang) has(f uint32) bool { return l.flags&f != 0 }

// Line highlights one line, which must already be free of control
// characters, and returns the spans that cover it with the state to pass
// with the next line.
func (l *Lang) Line(line string, st State) ([]Span, State) {
	l.init()
	switch l.sp {
	case spDiff:
		return diffLine(line), st
	case spMarkdown:
		return markdownLine(line, st)
	case spHTML:
		return htmlLine(line, st)
	case spNone, spJSON, spYAML, spTOML, spCSS, spDockerfile, spMakefile:
		// Other languages use the generic lexer below.
	}
	x := newLexer(l, line, st)
	x.run()
	return x.spans, x.encode()
}

// Highlight is Line with the spans written as text with SGR sequences.
func (l *Lang) Highlight(line string, st State) (string, State) {
	spans, next := l.Line(line, st)
	var b strings.Builder
	b.Grow(len(line) + 16)
	for _, s := range spans {
		on, off := Style(s.Class)
		if on == "" {
			b.WriteString(s.Text)
			continue
		}
		b.WriteString(on)
		b.WriteString(s.Text)
		b.WriteString(off)
	}
	return b.String(), next
}

// Style returns the SGR sequences that switch a class on and off. Only the
// terminal's own palette is used, so a theme decides the actual colors, and
// nothing is white or bright yellow, which disappear on a light background.
func Style(c Class) (on, off string) {
	switch c {
	case Comment:
		return "\x1b[2;3m", "\x1b[22;23m"
	case String, Add:
		return "\x1b[32m", "\x1b[39m"
	case Number, Constant:
		return "\x1b[33m", "\x1b[39m"
	case Keyword:
		return "\x1b[35m", "\x1b[39m"
	case Type, Attr, Var, Hunk:
		return "\x1b[36m", "\x1b[39m"
	case Func, Tag:
		return "\x1b[34m", "\x1b[39m"
	case Del:
		return "\x1b[31m", "\x1b[39m"
	case Header:
		return "\x1b[1m", "\x1b[22m"
	case Plain:
		// Plain text is unstyled.
	}
	return "", ""
}

// Lookup returns the language for the info string of a code fence, or nil
// when it is empty or unknown.
func Lookup(info string) *Lang {
	info = strings.TrimLeft(strings.TrimSpace(info), "{")
	if i := strings.IndexAny(info, " \t{},"); i >= 0 {
		info = info[:i]
	}
	info = strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(info), "language-"), ".")
	return byName(info)
}

// ForFile returns the language for a file name, or nil.
func ForFile(name string) *Lang {
	base := strings.ToLower(path.Base(name))
	switch base {
	case "dockerfile", "containerfile":
		return &dockerfile
	case "makefile", "gnumakefile":
		return &makefile
	}
	return byName(strings.TrimPrefix(path.Ext(base), "."))
}

func byName(n string) *Lang {
	switch n {
	case "go", "golang":
		return &golang
	case "rust", "rs":
		return &rust
	case "ts", "typescript", "tsx", "mts", "cts":
		return &typescript
	case "js", "javascript", "jsx", "mjs", "cjs", "node":
		return &javascript
	case "py", "python", "python3", "pyi":
		return &python
	case "swift":
		return &swift
	case "kt", "kotlin", "kts":
		return &kotlin
	case "java":
		return &java
	case "c", "h":
		return &clang
	case "cpp", "c++", "cc", "cxx", "hpp", "hh", "hxx":
		return &cpp
	case "cs", "csharp", "c#":
		return &csharp
	case "rb", "ruby":
		return &ruby
	case "sh", "bash", "zsh", "shell", "fish", "console", "shellscript":
		return &shell
	case "json", "jsonc", "json5":
		return &json
	case "yaml", "yml":
		return &yaml
	case "toml", "ini":
		return &toml
	case "sql", "psql", "sqlite", "mysql", "postgres", "postgresql":
		return &sql
	case "html", "htm", "xml", "svg", "xhtml", "plist":
		return &html
	case "css", "scss", "less":
		return &css
	case "md", "markdown":
		return &markdown
	case "dockerfile", "docker":
		return &dockerfile
	case "make", "makefile", "mk":
		return &makefile
	case "diff", "patch":
		return &diff
	}
	return nil
}
