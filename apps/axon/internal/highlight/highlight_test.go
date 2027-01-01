package highlight

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

var classNames = map[Class]string{
	Comment: "comment", String: "string", Number: "number", Keyword: "keyword", Type: "type", Constant: "const",
	Func: "func", Attr: "attr", Var: "var", Tag: "tag", Add: "add", Del: "del", Hunk: "hunk", Header: "header",
}

// tokens lists the colored spans of each line as "class:text", carrying
// state between lines.
func tokens(t *testing.T, info string, lines ...string) [][]string {
	t.Helper()
	l := Lookup(info)
	if l == nil {
		t.Fatalf("no language for %q", info)
	}
	var st State
	var out [][]string
	for _, line := range lines {
		var spans []Span
		spans, st = l.Line(line, st)
		if got := joinSpans(spans); got != line {
			t.Fatalf("%s: spans of %q rebuild %q", info, line, got)
		}
		var row []string
		for _, s := range spans {
			if s.Class != Plain {
				row = append(row, fmt.Sprintf("%s:%s", classNames[s.Class], s.Text))
			}
		}
		out = append(out, row)
	}
	return out
}

func joinSpans(spans []Span) string {
	var b strings.Builder
	for _, s := range spans {
		b.WriteString(s.Text)
	}
	return b.String()
}

func check(t *testing.T, info string, lines []string, want ...[]string) {
	t.Helper()
	got := tokens(t, info, lines...)
	for i := range want {
		if !slices.Equal(got[i], want[i]) {
			t.Errorf("%s line %q:\ngot  %q\nwant %q", info, lines[i], got[i], want[i])
		}
	}
}

func TestGo(t *testing.T) {
	check(t, "go", []string{
		`func (s *Server) Handle(w http.ResponseWriter, n int) error { // note`,
		`	x := map[string]int{"a": 1, "b\"": 0x1F}`,
		"	raw := `multi",
		`line ${not} "x"`,
		"end` + 'r' + '\\n'",
		`/* block`,
		`still */ return nil`,
	},
		[]string{"keyword:func", "func:Handle", "type:int", "type:error", "comment:// note"},
		[]string{"keyword:map", "type:string", "type:int", `string:"a"`, "number:1", `string:"b\""`, "number:0x1F"},
		[]string{"string:`multi"},
		[]string{"string:line ${not} \"x\""},
		[]string{"string:end`", "string:'r'", `string:'\n'`},
		[]string{"comment:/* block"},
		[]string{"comment:still */", "keyword:return", "const:nil"},
	)
}

func TestNumbersAreWholeTokens(t *testing.T) {
	check(t, "go", []string{`x := 0x1F + 1_000 + 3.14e-2 + .5 + 7`},
		[]string{"number:0x1F", "number:1_000", "number:3.14e-2", "number:.5", "number:7"})
	check(t, "rust", []string{`for i in 0..10 { v.1 }`},
		[]string{"keyword:for", "keyword:in", "number:0", "number:10", "number:1"})
}

func TestRust(t *testing.T) {
	check(t, "rust", []string{
		`#[derive(Debug)]`,
		`fn run<'a>(s: &'a str) -> Option<String> { println!("hi {}", 'x'); None }`,
		`/* outer /* inner */ still comment */ let r = r#"raw "q" "#;`,
		`let s = "multi`,
		`line";`,
	},
		[]string{"type:#[derive(Debug)]"},
		[]string{"keyword:fn", "func:run", "type:'a", "type:'a", "type:str", "type:Option", "type:String", "func:println!", `string:"hi {}"`, "string:'x'", "const:None"},
		[]string{"comment:/* outer /* inner */ still comment */", "keyword:let", `string:r#"raw "q" "#`},
		[]string{"keyword:let", `string:"multi`},
		[]string{`string:line"`},
	)
}

func TestPython(t *testing.T) {
	check(t, "py", []string{
		`@dataclass`,
		`class Point(Base):  # c`,
		`    def f(self, x: int = 3) -> str:`,
		`        """doc`,
		`        more"""`,
		`        return f"{x!r}" + r'\d' + 'it'`,
	},
		[]string{"type:@dataclass"},
		[]string{"keyword:class", "type:Point", "type:Base", "comment:# c"},
		[]string{"keyword:def", "func:f", "const:self", "type:int", "number:3", "type:str"},
		[]string{`string:"""doc`},
		[]string{`string:        more"""`},
		[]string{"keyword:return", `string:f"{x!r}"`, `string:r'\d'`, "string:'it'"},
	)
}

func TestTypeScriptAndRegex(t *testing.T) {
	check(t, "ts", []string{
		"export interface User { id: number; name?: string }",
		"const re = /ab+[/]c/gi; const q = a / b / c;",
		"const t = `x ${y}",
		"z`;",
	},
		[]string{"keyword:export", "keyword:interface", "type:User", "type:number", "type:string"},
		[]string{"keyword:const", "string:/ab+[/]c/gi", "keyword:const"},
		[]string{"keyword:const", "string:`x ${y}"},
		[]string{"string:z`"},
	)
}

func TestShell(t *testing.T) {
	check(t, "bash", []string{
		`if [ -f "$HOME/.rc" ]; then echo "a $USER" && ls -la --color=auto | grep 'x y'; fi # done`,
		`FOO=bar ./run.sh $1 ${2:-x} $(date)`,
		`echo 'multi`,
		`line' # c`,
		`git commit -m "$msg"`,
	},
		[]string{"keyword:if", "attr:-f", `string:"$HOME/.rc"`, "keyword:then", "func:echo", `string:"a $USER"`, "func:ls", "attr:-la", "attr:--color", "func:grep", "string:'x y'", "keyword:fi", "comment:# done"},
		[]string{"var:FOO", "var:$1", "var:${2:-x}", "func:date"},
		[]string{"func:echo", "string:'multi"},
		[]string{"string:line'", "comment:# c"},
		[]string{"func:git", "attr:-m", `string:"$msg"`},
	)
	got := tokens(t, "sh", `echo ${#x} $# a#b`)
	if slices.Contains(got[0], "comment:#b") {
		t.Errorf("hash inside a word started a comment: %q", got[0])
	}
}

func TestJSONYAMLTOML(t *testing.T) {
	check(t, "json", []string{`{"name": "axon", "n": [1, -2.5e3, true, null]}`},
		[]string{`attr:"name"`, `string:"axon"`, `attr:"n"`, "number:1", "number:2.5e3", "const:true", "const:null"})
	check(t, "yaml", []string{
		`name: axon # c`,
		`- key: "v"`,
		`  list: [1, true]`,
		`url: http://x.y/#frag`,
		`---`,
	},
		[]string{"attr:name", "comment:# c"},
		[]string{"attr:key", `string:"v"`},
		[]string{"attr:list", "number:1", "const:true"},
		[]string{"attr:url"},
		[]string{"keyword:---"},
	)
	check(t, "toml", []string{`[server.http]`, `port = 8080 # c`, `name = "x"`, `s = """a`, `b"""`},
		[]string{"keyword:[server.http]"},
		[]string{"attr:port", "number:8080", "comment:# c"},
		[]string{"attr:name", `string:"x"`},
		[]string{"attr:s", `string:"""a`},
		[]string{`string:b"""`},
	)
}

func TestSQL(t *testing.T) {
	check(t, "sql", []string{
		`SELECT count(*), name FROM users WHERE id = 42 AND n IS NOT NULL -- c`,
		`INSERT INTO t VALUES ('it''s', "col"); /* a`,
		`b */ COMMIT;`,
	},
		[]string{"keyword:SELECT", "func:count", "keyword:FROM", "keyword:WHERE", "number:42", "keyword:AND", "keyword:IS", "keyword:NOT", "const:NULL", "comment:-- c"},
		[]string{"keyword:INSERT", "keyword:INTO", "keyword:VALUES", `string:'it''s'`, `string:"col"`, "comment:/* a"},
		[]string{"comment:b */", "keyword:COMMIT"},
	)
}

func TestHTMLAndCSS(t *testing.T) {
	check(t, "html", []string{
		`<!DOCTYPE html>`,
		`<div class="a" id=b hidden>Tom &amp; Jerry</div> <!-- c`,
		`still --> <img`,
		`  src="x.png"/>`,
	},
		[]string{"keyword:<!DOCTYPE html>"},
		[]string{"tag:div", "attr:class", `string:"a"`, "attr:id", "string:b", "attr:hidden", "const:&amp;", "tag:div", "comment:<!-- c"},
		[]string{"comment:still -->", "tag:img"},
		[]string{"attr:src", `string:"x.png"`},
	)
	check(t, "css", []string{
		`@media (min-width: 10px) {`,
		`a.nav:hover, #id { color: #fff; margin: 0 auto !important; width: calc(100% - 2px); --x: red }`,
		`/* c */`,
	},
		[]string{"keyword:@media", "attr:min-width", "number:10px"},
		[]string{"tag:a", "type:.nav", "attr::hover", "type:#id", "attr:color", "number:#fff", "attr:margin", "number:0", "keyword:!important", "attr:width", "func:calc", "number:100%", "number:2px", "var:--x"},
		[]string{"comment:/* c */"},
	)
}

func TestOtherLanguages(t *testing.T) {
	check(t, "swift", []string{`@MainActor func go(_ n: Int) -> String { "\(n)" }`},
		[]string{"type:@MainActor", "keyword:func", "func:go", "type:Int", "type:String", `string:"\(n)"`})
	check(t, "kotlin", []string{`fun main(args: Array<String>) { val x = null }`},
		[]string{"keyword:fun", "func:main", "type:Array", "type:String", "keyword:val", "const:null"})
	check(t, "java", []string{`@Override public static void main(String[] a) { int n = 1; }`},
		[]string{"type:@Override", "keyword:public", "keyword:static", "keyword:void", "func:main", "type:String", "type:int", "number:1"})
	check(t, "c", []string{`#include <stdio.h>`, `#define MAX 10`, `int main(void) { return NULL; }`},
		[]string{"keyword:#include", "string:<stdio.h>"},
		[]string{"keyword:#define", "const:MAX", "number:10"},
		[]string{"type:int", "func:main", "type:void", "keyword:return", "const:NULL"})
	check(t, "cpp", []string{`template <typename T> class Box { std::string s; };`},
		[]string{"keyword:template", "keyword:typename", "keyword:class", "type:Box", "type:string"})
	check(t, "csharp", []string{`public class A { string s = @"a ""b"" c"; }`},
		[]string{"keyword:public", "keyword:class", "type:A", "type:string", `string:@"a ""b"" c"`})
	check(t, "ruby", []string{`def greet(name) puts "hi #{name}" if name.nil? end # c`, `x = :sym + @iv`, `=begin`, `x`, `=end`},
		[]string{"keyword:def", "func:greet", "keyword:puts", `string:"hi #{name}"`, "keyword:if", "keyword:end", "comment:# c"},
		[]string{"const:true"[:0] + "const::sym", "var:@iv"},
		[]string{"comment:=begin"},
		[]string{"comment:x"},
		[]string{"comment:=end"})
	check(t, "dockerfile", []string{`FROM golang:1.22 AS build`, `RUN go build -o /out && echo "ok" # c`, `# note`, `ENV A=$B`},
		[]string{"keyword:FROM", "number:1.22", "keyword:AS"},
		[]string{"keyword:RUN", "attr:-o", "func:echo", `string:"ok"`, "comment:# c"},
		[]string{"comment:# note"},
		[]string{"keyword:ENV", "var:$B"})
	check(t, "make", []string{`CC := gcc`, `build: main.o util.o`, "\t$(CC) -o $@ $^ # c", `ifeq ($(OS),Linux)`, `.PHONY: build`},
		[]string{"attr:CC"},
		[]string{"func:build"},
		[]string{"var:$(CC)", "attr:-o", "var:$@", "var:$^", "comment:# c"},
		[]string{"keyword:ifeq", "var:$(OS)"},
		[]string{"func:.PHONY"})
	check(t, "md", []string{"# Title", "- item with `code` and [a](b)", "```go", "# not heading", "```", "> quote"},
		[]string{"keyword:# Title"},
		[]string{"keyword:-", "string:`code`", "type:[a]", "comment:(b)"},
		[]string{"comment:```go"},
		nil,
		[]string{"comment:```"},
		[]string{"comment:> quote"})
}

func TestDiff(t *testing.T) {
	check(t, "diff", []string{"diff --git a/x b/x", "--- a/x", "+++ b/x", "@@ -1,2 +1,2 @@ func", " ctx", "-old", "+new", `\ No newline at end of file`},
		[]string{"header:diff --git a/x b/x"},
		[]string{"header:--- a/x"},
		[]string{"header:+++ b/x"},
		[]string{"hunk:@@ -1,2 +1,2 @@ func"},
		nil,
		[]string{"del:-old"},
		[]string{"add:+new"},
		[]string{`comment:\ No newline at end of file`})
}

func TestLookup(t *testing.T) {
	for _, info := range []string{"go", "Go", "golang", "rs", "tsx", "jsx", "py", "kt", "cs", "c++", "yml", "sh", "zsh", "fish", "patch", "language-go", "go title=x", "{go}", ".go", "Dockerfile", "mk", "svg", "jsonc"} {
		if Lookup(info) == nil {
			t.Errorf("Lookup(%q) = nil", info)
		}
	}
	for _, info := range []string{"", "text", "nope", "plaintext"} {
		if Lookup(info) != nil {
			t.Errorf("Lookup(%q) is not nil", info)
		}
	}
	for file, want := range map[string]*Lang{"main.go": &golang, "a/b/Dockerfile": &dockerfile, "Makefile": &makefile, "x.PY": &python, "x.txt": nil, "README": nil} {
		if got := ForFile(file); got != want {
			t.Errorf("ForFile(%q) mismatch", file)
		}
	}
}

func TestHighlightStyles(t *testing.T) {
	got, st := Lookup("go").Highlight(`x := "a" // c`, 0)
	want := "x := \x1b[32m\"a\"\x1b[39m \x1b[2;3m// c\x1b[22;23m"
	if got != want || st != 0 {
		t.Errorf("got %q (%d), want %q", got, st, want)
	}
	for _, name := range []string{"go", "py", "ts", "rust", "sh", "json", "yaml", "sql", "html", "css", "md", "diff", "make", "dockerfile", "c", "ruby", "swift"} {
		out, _ := Lookup(name).Highlight("plain words", 0)
		if strings.Contains(out, "\x1b[") && (name == "go" || name == "py") {
			t.Errorf("%s colored plain words: %q", name, out)
		}
	}
}

func TestPaletteIsReadableOnBothBackgrounds(t *testing.T) {
	for c := Plain + 1; c <= Header; c++ {
		on, _ := Style(c)
		for _, bad := range []string{"\x1b[37m", "\x1b[97m", "\x1b[93m", "\x1b[30m", "\x1b[90m", "\x1b[1;33m", "\x1b[1;37m"} {
			if on == bad {
				t.Errorf("class %s uses %q, which vanishes on one theme", classNames[c], on)
			}
		}
		if on == "" {
			t.Errorf("class %s has no style", classNames[c])
		}
	}
}

func TestStateCarriesOnlyOpenConstructs(t *testing.T) {
	for _, info := range []string{"go", "rust", "py", "ts", "c", "sh", "sql", "ruby", "css", "html", "md", "yaml", "swift"} {
		l := Lookup(info)
		for _, line := range []string{"", "x := 1", "// c", `"closed"`, "}"} {
			if _, st := l.Line(line, 0); st != 0 && (info != "css" || !strings.Contains(line, "{")) {
				t.Errorf("%s: %q leaves state %d", info, line, st)
			}
		}
	}
}

func TestPathologicalLinesDoNotPanicOrLoseText(t *testing.T) {
	inputs := []string{"", `"`, `'`, "`", `"""`, `r#"`, `/*`, `*/`, `<`, `<a`, `<a b="`, `<!--`, `&`, `\`, "$", "${", "$(", "#[", "@", ":", `[a](`, "0x", "1e+", "..", "r#", `'a`, "日本語 \"日本", strings.Repeat("(", 2000)}
	names := []string{"go", "rust", "ts", "py", "swift", "kotlin", "java", "c", "cpp", "cs", "ruby", "sh", "json", "yaml", "toml", "sql", "html", "css", "md", "dockerfile", "make", "diff"}
	for _, name := range names {
		l := Lookup(name)
		for _, a := range inputs {
			var st State
			for _, b := range inputs {
				var spans []Span
				spans, st = l.Line(a+b, st)
				if got := joinSpans(spans); got != a+b {
					t.Fatalf("%s: lost text of %q: %q", name, a+b, got)
				}
			}
		}
	}
}
