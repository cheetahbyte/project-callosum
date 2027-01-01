package fsearch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestHitKeepsOnlyFilesUnderDir(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"a.go", "pkg/b.go", "pkg/odd (1)", "other/c.go"} {
		p := filepath.Join(root, f)
		_ = os.MkdirAll(filepath.Dir(p), 0o750)
		_ = os.WriteFile(p, nil, 0o600)
	}
	c := &Client{cwd: root}
	dir := filepath.Join(root, "pkg")
	lines := []string{"pkg/b.go (modified)", "pkg/odd (1)", "pkg/", "other/c.go", "cursor: 20", "no exact match for 'b'; closest:", "0 files match 'zz' in " + root, ""}
	var got []string
	for _, l := range lines {
		if rel, ok := c.hit(dir, l); ok {
			got = append(got, rel)
		}
	}
	if want := []string{"b.go", "odd (1)"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "d.txt"), nil, 0o600)
	if rel, ok := c.hit(outside, "d.txt"); !ok || rel != "d.txt" {
		t.Errorf("a folder outside the project: got %q, %v", rel, ok)
	}
}

func realTemp(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func mkdirs(t *testing.T, root string, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(root, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDirQueryScopes(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	home, root := realTemp(t), realTemp(t)
	t.Setenv("HOME", home)
	session := filepath.Join(root, "session")
	cwd := filepath.Join(root, "work", "repo")
	mkdirs(t, root, "session/projects", "work/repo/projects")
	mkdirs(t, home, "Developer", "My Projects")
	dev := filepath.Join(home, "Developer")
	missing := filepath.Join(root, "missing")
	c := &Client{cwd: session}
	cases := []struct {
		path, root, scope, query string
		ok                       bool
	}{
		{"ax", "", "/", "ax", true},
		{"ax", "/", "/", "ax", true},
		{"@ax", "", "/", "@ax", true},
		{"/ax", "", "/", "ax", true},
		{"./ax", "", cwd, "ax", true},
		{"../ax", "", filepath.Join(root, "work"), "ax", true},
		{"projects/ax", "", filepath.Join(cwd, "projects"), "ax", true},
		{"~/ax", "", home, "ax", true},
		{"~/Developer/ax", "", dev, "ax", true},
		{"~/My Projects/ax", "", filepath.Join(home, "My Projects"), "ax", true},
		{root + "/work/ax", "", filepath.Join(root, "work"), "ax", true},
		{"", "", "", "", false},
		{"ax/", "", "", "", false},
		{".", "", "", "", false},
		{"..", "", "", "", false},
		{"~", "", "", "", false},
		{"a/..", "", "", "", false},
		{"My Project", "", "", "", false},
		{"~/My Project", "", "", "", false},

		{"ax", root, root, "ax", true},
		{"ax", "~/Developer", dev, "ax", true},
		{"ax", "~", home, "ax", true},
		{"ax", "projects", filepath.Join(session, "projects"), "ax", true},
		{"@ax", "~/Developer", dev, "@ax", true},
		{"ax", missing, missing, "ax", true},

		{"./ax", "~/Developer", cwd, "ax", true},
		{"../ax", "projects", filepath.Join(root, "work"), "ax", true},
		{"projects/ax", "~/Developer", filepath.Join(cwd, "projects"), "ax", true},
		{"~/ax", "projects", home, "ax", true},
		{"/ax", "~/Developer", "/", "ax", true},
		{root + "/work/ax", "~/Developer", filepath.Join(root, "work"), "ax", true},
		{"./ax", missing, cwd, "ax", true},
		{"~/Developer/ax", missing, dev, "ax", true},

		{"", "~/Developer", "", "", false},
		{"ax/", "~/Developer", "", "", false},
		{"My Project", "~/Developer", "", "", false},
	}
	for _, tc := range cases {
		scope, query, ok := c.dirQuery(tc.path, cwd, tc.root)
		if ok != tc.ok || scope != tc.scope || query != tc.query {
			t.Errorf("%q in %q: got %q %q %v, want %q %q %v", tc.path, tc.root, scope, query, ok, tc.scope, tc.query, tc.ok)
		}
	}
}

func TestDirQueryRelativeRootFollowsTheSession(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	t.Setenv("HOME", realTemp(t))
	root := realTemp(t)
	session := filepath.Join(root, "session")
	mkdirs(t, root, "session/projects", "a/projects", "b/projects")
	c := &Client{cwd: session}
	for _, cwd := range []string{filepath.Join(root, "a"), filepath.Join(root, "b")} {
		scope, query, ok := c.dirQuery("ax", cwd, "projects")
		if want := filepath.Join(session, "projects"); !ok || scope != want || query != "ax" {
			t.Errorf("bare name from %s: got %q %q %v, want %q", cwd, scope, query, ok, want)
		}
		scope, query, ok = c.dirQuery("projects/ax", cwd, "projects")
		if want := filepath.Join(cwd, "projects"); !ok || scope != want || query != "ax" {
			t.Errorf("explicit prefix from %s: got %q %q %v, want %q", cwd, scope, query, ok, want)
		}
	}
}

func TestDirHitsKeepsOnlyDirectoriesInScope(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	root := realTemp(t)
	project := filepath.Join(root, "proj")
	mkdirs(t, root, "proj/internal/fsearch", "proj/internal/testfsearch", "proj/internal/odd (1)", "proj/other", "outside/a", "outside/c", "pkg/y", "pkg2/x")
	_ = os.WriteFile(filepath.Join(project, "internal", "file.go"), nil, 0o600)
	_ = os.WriteFile(filepath.Join(root, "outside", "f.txt"), nil, 0o600)
	in := func(p string) string { return filepath.Join(root, p) }
	cases := []struct {
		name, scope string
		lines       []string
		max         int
		want        []string
	}{
		{"project-relative", in("proj/internal"), []string{
			"internal/fsearch/", "internal/testfsearch/ (modified)", "internal/fsearch/", in("proj/internal/fsearch") + "/",
			"internal/odd (1)/", "internal/missing/", "internal/file.go", "other/", "cursor: 20",
			"no exact match for 'x'; closest:", "0 files match 'zz' in " + root, "",
		}, 50, []string{in("proj/internal/fsearch"), in("proj/internal/testfsearch"), in("proj/internal/odd (1)")}},
		{"scope-relative", in("outside"), []string{"a/", "b/", "f.txt", in("outside/c") + "/", "c/"}, 50,
			[]string{in("outside/a"), in("outside/c")}},
		{"sibling prefix", in("pkg"), []string{in("pkg2/x") + "/", "../pkg2/x/", in("pkg") + "/", in("pkg/y") + "/", in("pkg") + "/../pkg2/x/"}, 50,
			[]string{in("pkg/y")}},
		{"whole disk", "/", []string{in("proj/other") + "/", "axon-no-such-dir-7f3a/", in("outside/f.txt"), "cursor: 50"}, 50,
			[]string{in("proj/other")}},
		{"max", in("outside"), []string{"a/", "c/"}, 1, []string{in("outside/a")}},
	}
	for _, c := range cases {
		out := ""
		for _, l := range c.lines {
			out += l + "\r\n"
		}
		got := dirHits(project, c.scope, out, c.max)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestClosedClientStartsNoChild(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	dir := t.TempDir()
	c := &Client{command: filepath.Join(dir, "no-such-fsearch"), cwd: dir}
	c.Close()
	c.Close()
	if _, err := c.Call(context.Background(), "find_files", nil); !errors.Is(err, errClosed) {
		t.Errorf("call on a closed client: %v", err)
	}
	dirs, err := c.FindDirectories(context.Background(), "ax", dir, "", 50)
	if err == nil || dirs != nil || !strings.Contains(err.Error(), errClosed.Error()) {
		t.Errorf("lookup on a closed client: %q %v", dirs, err)
	}
	if c.cl != nil {
		t.Error("a closed client holds a child")
	}
}

func TestFindDirectoriesChecksTheChosenScope(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	t.Setenv("HOME", realTemp(t))
	root := realTemp(t)
	mkdirs(t, root, "ok")
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(root, "missing")
	c := &Client{command: filepath.Join(root, "no-such-fsearch"), cwd: root}
	c.Close()
	cases := []struct{ name, path, root, want string }{
		{"missing root", "ax", missing, "cdSearchRoot " + missing + " does not exist"},
		{"relative missing root", "ax", "nope", "cdSearchRoot " + filepath.Join(root, "nope") + " does not exist"},
		{"file root", "ax", file, "cdSearchRoot " + file + " is not a directory"},
		{"missing prefix", missing + "/ax", "", "search directory " + missing + " does not exist"},
		{"file prefix", file + "/ax", "", "search directory " + file + " is not a directory"},
		{"default root", "ax", "", errClosed.Error()},
		{"valid root", "ax", filepath.Join(root, "ok"), errClosed.Error()},
		{"prefix beats a missing root", "ok/ax", missing, errClosed.Error()},
		{"prefix beats a file root", "./ax", file, errClosed.Error()},
	}
	for _, tc := range cases {
		dirs, err := c.FindDirectories(context.Background(), tc.path, root, tc.root, 50)
		if err == nil || dirs != nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %q %v, want an error containing %q", tc.name, dirs, err, tc.want)
		}
	}
	if c.cl != nil {
		t.Error("a closed client holds a child")
	}
}
