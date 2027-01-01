package web

import (
	"strings"
	"testing"
	"time"
)

func TestExtractDropsChrome(t *testing.T) {
	var b strings.Builder
	b.WriteString("<body><p>keep</p>")
	for _, tag := range []string{"script", "style", "noscript", "svg", "nav", "header", "footer", "aside", "form", "iframe", "template", "button", "select", "dialog"} {
		b.WriteString("<" + tag + ">GONE-" + tag + "</" + tag + ">")
	}
	b.WriteString("<!-- GONE-comment --><script>var s = '</div> GONE-script2';</script>")
	b.WriteString("<nav><nav>GONE-inner</nav>GONE-after-inner</nav><p>end</p></body>")
	_, md := HTMLToMarkdown(b.String(), "https://e.com/")
	if strings.Contains(md, "GONE") {
		t.Errorf("chrome survived: %q", md)
	}
	if md != "keep\n\nend" {
		t.Errorf("markdown = %q, want %q", md, "keep\n\nend")
	}
}

func TestExtractPrefersMain(t *testing.T) {
	cases := []struct{ name, html, want string }{
		{"main", "<body><p>out</p><article>art</article><main><p>in</p></main></body>", "in"},
		{"article", "<body><p>out</p><article><p>art</p></article></body>", "art"},
		{"body", "<html><head><title>t</title></head><body><p>b</p></body></html>", "b"},
	}
	for _, c := range cases {
		if _, md := HTMLToMarkdown(c.html, "https://e.com/"); md != c.want {
			t.Errorf("%s: markdown = %q, want %q", c.name, md, c.want)
		}
	}
}

func TestExtractBlocks(t *testing.T) {
	html := `<h2>A</h2><p>one</p><div>two</div><ul><li>x</li><li>y</li></ul>l1<br>l2 <strong>s</strong> <b>b</b> <em>e</em> <i>i</i> <code>c</code>` +
		"<pre><code class=\"language-go\">a &lt; b\n\n\n  c\n</code></pre>"
	_, md := HTMLToMarkdown(html, "https://e.com/")
	want := "## A\n\none\n\ntwo\n\n- x\n- y\n\nl1\nl2 **s** **b** *e* *i* `c`\n\n```go\na < b\n\n\n  c\n```"
	if md != want {
		t.Errorf("markdown =\n%q\nwant\n%q", md, want)
	}
}

func TestExtractLinks(t *testing.T) {
	html := `<a href="/x">X</a> <a href="#top">top</a> <a href="javascript:void(0)">js</a> <a href="/gone"> </a> <a href="https://o.com/p?a=1&amp;b=2"><b>O</b></a>`
	_, md := HTMLToMarkdown(html, "https://e.com/a/")
	want := "[X](https://e.com/x) top js [O](https://o.com/p?a=1&b=2)"
	if md != want {
		t.Errorf("markdown = %q, want %q", md, want)
	}
}

func TestExtractTable(t *testing.T) {
	html := `<table><tr><th>h1</th><th>h2</th></tr><tr><td>a</td><td>b|c</td></tr></table>`
	_, md := HTMLToMarkdown(html, "https://e.com/")
	want := "| h1 | h2 |\n| --- | --- |\n| a | b\\|c |"
	if md != want {
		t.Errorf("markdown = %q, want %q", md, want)
	}
}

func TestExtractEntitiesAndSpace(t *testing.T) {
	html := "<html><head><title> A <b>&amp;</b>\n B </title></head><body><p>x &amp; &#x41; &nbsp;y     z</p>\n\n\n\n<p>w</p></body></html>"
	title, md := HTMLToMarkdown(html, "https://e.com/")
	if title != "A & B" {
		t.Errorf("title = %q", title)
	}
	if md != "x & A y z\n\nw" {
		t.Errorf("markdown = %q", md)
	}
}

func TestExtractMalformedInput(t *testing.T) {
	inputs := map[string]string{
		"unterminated tag":     "<p>text <a href=\"x",
		"unterminated comment": "<p>a</p><!-- never ends",
		"unterminated script":  "<p>a</p><script>var x = '<p>b",
		"unterminated skip":    "<p>a</p><nav><p>b",
		"huge attribute":       "<a href=\"/x\" data-x=\"" + strings.Repeat("a", 3<<20) + "\">L</a>",
		"deep nesting":         strings.Repeat("<div><b><i><nav>", 200000),
		"deep content":         strings.Repeat("<div><span><b>x", 300000),
		"many open links":      strings.Repeat("<a href=\"/x\">y", 200000),
		"many open pre":        strings.Repeat("<pre>y<code>", 200000),
		"lone angle":           "a < b <3 </ <>",
		"unterminated entity":  "&amp &#; &#x110000; &#xZ;",
	}
	for name, in := range inputs {
		done := make(chan struct{})
		go func() {
			defer close(done)
			HTMLToMarkdown(in, "https://e.com/")
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: did not finish", name)
		}
	}
}
