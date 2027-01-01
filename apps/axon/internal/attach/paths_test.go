package attach

import (
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSplitPaths(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
		ok   bool
	}{
		{"plain", "/tmp/a.png", []string{"/tmp/a.png"}, true},
		{"trailing space from a drop", "/tmp/a.png ", []string{"/tmp/a.png"}, true},
		{"escaped space", `/tmp/my\ shot.png`, []string{"/tmp/my shot.png"}, true},
		{"escaped parenthesis", `/tmp/shot\ \(1\).png`, []string{"/tmp/shot (1).png"}, true},
		{"single quotes", `'/tmp/my shot.png'`, []string{"/tmp/my shot.png"}, true},
		{"double quotes", `"/tmp/my shot.png"`, []string{"/tmp/my shot.png"}, true},
		{"backslash in single quotes", `'/tmp/a\b.png'`, []string{`/tmp/a\b.png`}, true},
		{"two paths", `/tmp/a.png /tmp/b.png`, []string{"/tmp/a.png", "/tmp/b.png"}, true},
		{"newline separated", "/tmp/a.png\n/tmp/b.png\n", []string{"/tmp/a.png", "/tmp/b.png"}, true},
		{"mixed escapes", `/tmp/a\ b.png '/tmp/c d.png'`, []string{"/tmp/a b.png", "/tmp/c d.png"}, true},
		{"file url", "file:///tmp/a.png", []string{"/tmp/a.png"}, true},
		{"file url with encoding", "file:///tmp/my%20shot.png", []string{"/tmp/my shot.png"}, true},
		{"file url localhost", "file://localhost/tmp/a.png", []string{"/tmp/a.png"}, true},
		{"file url other host", "file://server/tmp/a.png", nil, false},
		{"relative path", "a.png", nil, false},
		{"prose", "see /tmp/a.png for details", nil, false},
		{"empty", "", nil, false},
		{"blank", "  \n ", nil, false},
		{"unterminated quote", `'/tmp/a.png`, nil, false},
		{"empty quotes", `''`, []string{}, false},
	}
	for _, c := range cases {
		got, ok := splitPaths(c.in)
		if ok != c.ok || ok && !slices.Equal(got, c.want) {
			t.Errorf("%s: splitPaths(%q) = %q, %v, want %q, %v", c.name, c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestSplitPathsHome(t *testing.T) {
	t.Setenv("HOME", "/home/x")
	got, ok := splitPaths("~/pics/a.png")
	if !ok || !slices.Equal(got, []string{"/home/x/pics/a.png"}) {
		t.Errorf("splitPaths(~/…) = %q, %v", got, ok)
	}
}

func TestImagePaths(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	png := encode(t, "png", 2, 2)
	a := write("a.png", png)
	spaced := write("my shot.PNG", png)
	jpg := write("b.jpeg", encode(t, "jpeg", 8, 8))
	fake := write("fake.png", []byte("not an image at all"))
	txt := write("notes.txt", png)
	noExt := write("noext", png)
	escape := func(p string) string {
		out := ""
		for _, r := range p {
			if r == ' ' {
				out += `\`
			}
			out += string(r)
		}
		return out
	}

	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"one", a, []string{a}},
		{"escaped space", escape(spaced), []string{spaced}},
		{"quoted", "'" + spaced + "'", []string{spaced}},
		{"file url", (&url.URL{Scheme: "file", Path: spaced}).String(), []string{spaced}},
		{"two", a + " " + jpg, []string{a, jpg}},
		{"dropped with trailing space", escape(spaced) + " ", []string{spaced}},
		{"wrong magic bytes", fake, nil},
		{"wrong extension", txt, nil},
		{"no extension", noExt, nil},
		{"missing file", filepath.Join(dir, "gone.png"), nil},
		{"directory", dir, nil},
		{"image and text", a + " hello", nil},
		{"image and fake", a + " " + fake, nil},
		{"text only", "just some text", nil},
		{"multi-line text", "line one\nline two", nil},
	}
	for _, c := range cases {
		if got := ImagePaths(c.in); !slices.Equal(got, c.want) {
			t.Errorf("%s: ImagePaths(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}
