package skills_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/skills"
)

// put writes a fixture SKILL.md for name under base/.agents/skills.
func put(t *testing.T, base, name, content string) {
	t.Helper()
	dir := filepath.Join(base, ".agents", "skills", name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func skill(name, desc, body string) string {
	return "---\nname: " + name + "\ndescription: " + desc + "\n---\n" + body + "\n"
}

func roots(t *testing.T) skills.Roots {
	t.Helper()
	return skills.Roots{Workspace: t.TempDir(), Home: t.TempDir()}
}

func TestLoadSendsBodyWithoutFrontmatter(t *testing.T) {
	r := roots(t)
	content := skill("tidy", "Tidy imports", "  Run the formatter.\n\nThen stop.  ")
	put(t, r.Workspace, "tidy", content)
	s, err := skills.Load(r, "tidy")
	if err != nil {
		t.Fatal(err)
	}
	if s.Unusable != "" || s.Body != "Run the formatter.\n\nThen stop." || s.Source != skills.SourceProject ||
		s.Path != ".agents/skills/tidy/SKILL.md" || s.Size != int64(len(content)) || len(s.SHA256) != 64 {
		t.Fatalf("got %+v", s)
	}
}

func TestUserRootWinsCollisionEvenWhenBroken(t *testing.T) {
	r := roots(t)
	put(t, r.Workspace, "review", skill("review", "project review", "PROJECT BODY"))
	put(t, r.Home, "review", skill("review", "user review", "USER BODY"))
	s, err := skills.Load(r, "review")
	if err != nil || s.Source != skills.SourceUser || s.Body != "USER BODY" || s.Path != "~/.agents/skills/review/SKILL.md" {
		t.Fatalf("got %+v, %v; want the user skill", s, err)
	}
	put(t, r.Home, "review", "no frontmatter\n")
	s, err = skills.Load(r, "review")
	if err != nil || s.Source != skills.SourceUser || s.Unusable != skills.UnusableNoFrontmatter || s.Body != "" {
		t.Fatalf("got %+v, %v; want the broken user skill, not the project's", s, err)
	}
}

func TestLoadUnknownAndInvalidNames(t *testing.T) {
	r := roots(t)
	put(t, r.Workspace, "other", skill("other", "d", "b"))
	if err := os.MkdirAll(filepath.Join(r.Home, ".agents", "skills", "empty-dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"missing", "empty-dir", "../other", "Other", "-x", ""} {
		if _, err := skills.Load(r, name); !errors.Is(err, skills.ErrNotFound) {
			t.Errorf("Load(%q) = %v, want ErrNotFound", name, err)
		}
	}
}

func TestListShowsSourcesShadowingAndReasons(t *testing.T) {
	r := roots(t)
	put(t, r.Workspace, "review", skill("review", "project review", "b"))
	put(t, r.Home, "review", skill("review", "user review", "b"))
	put(t, r.Workspace, "folded", "---\nname: folded\ndescription: >\n  first\n  second\n---\nbody\n")
	put(t, r.Workspace, "mismatch", skill("other", "d", "b"))
	put(t, r.Workspace, "nodesc", "---\nname: nodesc\n---\nbody\n")
	put(t, r.Workspace, "nofm", "body only\n")
	put(t, r.Workspace, "huge", skill("huge", "d", strings.Repeat("a", 32<<10)))
	put(t, r.Workspace, "Bad_Name", skill("Bad_Name", "d", "b"))
	put(t, r.Workspace, "blank", skill("blank", "d", "  "))
	if err := os.WriteFile(filepath.Join(r.Workspace, ".agents", "skills", "loose.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	put(t, r.Workspace, ".hidden", skill(".hidden", "d", "b"))

	// A project symlink out of the workspace is refused; a user one is followed.
	outside := t.TempDir()
	put(t, outside, "linked", skill("linked", "linked skill", "b"))
	target := filepath.Join(outside, ".agents", "skills", "linked")
	if err := os.Symlink(target, filepath.Join(r.Workspace, ".agents", "skills", "linked")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(target, filepath.Join(r.Home, ".agents", "skills", "linked")); err != nil {
		t.Fatal(err)
	}

	list, problems := skills.List(r)
	if len(problems) != 0 {
		t.Fatalf("problems %v", problems)
	}
	var got []string
	for _, s := range list {
		got = append(got, strings.Join([]string{s.Name, s.Source, s.Unusable, s.ShadowedBy, s.Description}, "|"))
	}
	want := []string{
		"Bad_Name|project|bad_name||",
		"blank|project|empty||",
		"folded|project|||first second",
		"huge|project|too_large||",
		"linked|user|||linked skill",
		"linked|project|outside|user|",
		"mismatch|project|name_mismatch||",
		"nodesc|project|no_description||",
		"nofm|project|no_frontmatter||",
		"review|user|||user review",
		"review|project||user|project review",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("list:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, s := range list {
		if s.Body != "" {
			t.Errorf("List returned the body of %s", s.Name)
		}
	}
}

func TestListWithoutRoots(t *testing.T) {
	list, problems := skills.List(skills.Roots{Workspace: t.TempDir()})
	if len(list) != 0 || len(problems) != 0 {
		t.Fatalf("list %v, problems %v", list, problems)
	}
}

func TestProjectRootSymlinkOutsideIsAProblem(t *testing.T) {
	r := roots(t)
	outside := t.TempDir()
	put(t, outside, "x", skill("x", "d", "b"))
	if err := os.MkdirAll(filepath.Join(r.Workspace, ".agents"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, ".agents", "skills"), filepath.Join(r.Workspace, ".agents", "skills")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	list, problems := skills.List(r)
	if len(list) != 0 || len(problems) != 1 || problems[0] != (skills.Problem{Source: skills.SourceProject, Reason: "outside"}) {
		t.Fatalf("list %v, problems %v", list, problems)
	}
	// Load reports the escape as unusable rather than not found.
	if s, err := skills.Load(r, "x"); err != nil || s.Unusable != "outside" || s.Body != "" {
		t.Fatalf("Load = %+v, %v", s, err)
	}
}

func TestValidName(t *testing.T) {
	for name, want := range map[string]bool{
		"a": true, "code-review": true, "x1-2": true, strings.Repeat("a", 64): true,
		"": false, "-a": false, "a-": false, "a--b": false, "A": false, "a_b": false, strings.Repeat("a", 65): false, "a/b": false,
	} {
		if skills.ValidName(name) != want {
			t.Errorf("ValidName(%q) = %t", name, !want)
		}
	}
}
