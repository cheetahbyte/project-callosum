package prompt

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSkillPromptDescriptionOnlyChangesIndex(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AXON_HOME", home)
	for name, extra := range map[string]string{
		"brief":  "prompt-description: Run on review",
		"blank":  `prompt-description: "  "`,
		"manual": "prompt-description: Never index\ndisable-model-invocation: true",
	} {
		dir := filepath.Join(home, "skills", name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		src := "---\nname: " + name + "\ndescription: Menu for " + name + "\n" + extra + "\n---\nBody"
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	skills := LoadSkills(Sources{Root: home})
	if len(skills) != 3 || skills[1].Description != "Menu for brief" {
		t.Fatalf("menu skills: %+v", skills)
	}
	index := SkillsSection(skills)
	if !strings.HasSuffix(index, "- blank: Menu for blank\n- brief: Run on review") {
		t.Fatalf("unexpected skills index: %s", index)
	}
}

func TestSharedInstructions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, ".axon")
	t.Setenv("AXON_HOME", root)
	project := filepath.Join(home, "project")
	cwd := filepath.Join(project, "sub")
	shared := filepath.Join(home, ".agents", "AGENTS.md")
	global := filepath.Join(root, "AGENTS.md")
	local := filepath.Join(project, "AGENTS.md")
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(shared, "Shared global instructions")
	write(global, "Axon global instructions")
	write(local, "Project instructions")
	if err := os.MkdirAll(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	want := []string{shared, global, local}
	if got := InstructionFiles(root, cwd); !reflect.DeepEqual(got, want) {
		t.Fatalf("InstructionFiles = %v, want %v", got, want)
	}
	rendered := Build(Sources{Root: root, Cwd: cwd}, nil)
	previous := -1
	for _, text := range []string{"Shared global instructions", "Axon global instructions", "Project instructions"} {
		at := strings.Index(rendered, text)
		if strings.Count(rendered, text) != 1 || at <= previous {
			t.Fatalf("instructions missing, duplicated, or out of order: %s", rendered)
		}
		previous = at
	}
	if got := InstructionFiles("", cwd); !reflect.DeepEqual(got, []string{local}) {
		t.Fatalf("project-only instruction files = %v", got)
	}

	// A root pointing at the shared directory must not inject it twice.
	link := filepath.Join(home, "linked-root")
	if err := os.Symlink(filepath.Dir(shared), link); err != nil {
		t.Fatal(err)
	}
	if got := InstructionFiles(link, cwd); !reflect.DeepEqual(got, []string{shared, local}) {
		t.Fatalf("symlinked global instruction files = %v", got)
	}
}

func TestMissingSharedInstructions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, ".axon")
	t.Setenv("AXON_HOME", root)
	if got := InstructionFiles(root, ""); len(got) != 0 {
		t.Fatalf("missing instruction files = %v", got)
	}
}

// Parts splits the prompt by source without changing it: the parts join to
// the prompt the sections made before the split.
func TestPartsKeepThePrompt(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, ".axon")
	project := filepath.Join(home, "project")
	for path, text := range map[string]string{
		filepath.Join(home, ".agents", "AGENTS.md"): "Shared\n",
		filepath.Join(root, "AGENTS.md"):            "  Global  ",
		filepath.Join(root, "APPEND_SYSTEM.md"):     "Addendum",
		filepath.Join(project, "CLAUDE.md"):         "Project",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	skills := []Skill{{Name: "s", Description: "does s", Path: filepath.Join(home, "skills", "s", "SKILL.md")}}
	src := Sources{Root: root, Cwd: project, ToolGuidance: "Use tools."}

	section := func(name, content string) string {
		return "<" + name + ">\n" + content + "\n</" + name + ">"
	}
	want := strings.Join([]string{
		strings.TrimSpace(basePrompt),
		section("tools", "Use tools."),
		section("addendum", "Addendum"),
		section("project_context", "Project-specific instructions and guidelines:\n\n"+InstructionBlocks(InstructionFiles(root, project))),
		section("skills", SkillsSection(skills)),
		section("environment", Environment(project)),
		section("cwd", project),
	}, "\n\n")
	parts := Parts(src, skills)
	if got := Text(parts); got != want {
		t.Fatalf("parts join to\n%s\nwant\n%s", got, want)
	}
	if got := Build(src, skills); got != want {
		t.Fatal("Build differs from the joined parts")
	}
	var names []string
	for _, p := range parts {
		names = append(names, p.Name)
	}
	wantNames := []string{"Base guidance", "Tool guidance", "APPEND_SYSTEM.md",
		filepath.Join(home, ".agents", "AGENTS.md"), filepath.Join(root, "AGENTS.md"), filepath.Join(project, "CLAUDE.md"),
		"Skills index", "Environment", "Working directory"}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("part names = %v, want %v", names, wantNames)
	}
}
