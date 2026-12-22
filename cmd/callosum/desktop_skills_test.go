package main

import (
	"os"
	"path/filepath"
	"testing"
)

func putDesktopSkill(t *testing.T, root, name, text string) {
	t.Helper()
	dir := filepath.Join(root, ".agents", "skills", name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDesktopSkillReadListsUsableUnshadowedSkillsOffline(t *testing.T) {
	ws, home, data := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "not-created")
	putDesktopSkill(t, home, "review", "---\nname: review\ndescription: User review\n---\nUSER_BODY\n")
	putDesktopSkill(t, ws, "review", "---\nname: review\ndescription: Project review\n---\nPROJECT_BODY\n")
	putDesktopSkill(t, ws, "release", "---\nname: release\ndescription: Project release\n---\nRELEASE_BODY\n")
	putDesktopSkill(t, home, "broken", "no frontmatter")
	putDesktopSkill(t, ws, "broken", "---\nname: broken\ndescription: Hidden by the broken user copy\n---\nSHADOWED_BODY\n")
	userOnly := `{"version":1,"skills":[{"name":"review","source":"user","description":"User review"}]}`
	all := `{"version":1,"skills":[{"name":"release","source":"project","description":"Project release"},{"name":"review","source":"user","description":"User review"}]}`
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"read", "skills"}, all},
		{[]string{"read", "skills", "--user-only"}, userOnly},
	} {
		out, diag, code := runChild(t, ws, []string{"HOME=" + home, "CALLOSUM_HOME=" + data}, tc.args...)
		if code != 0 || diag != "" || out != tc.want+"\n" {
			t.Fatalf("%v: status %d, stdout %q, stderr %q", tc.args, code, out, diag)
		}
	}
	if _, err := os.Stat(data); !os.IsNotExist(err) {
		t.Fatalf("offline skills listing touched history: %v", err)
	}
}
