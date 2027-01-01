package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadTemplatesProvidesSuperWithoutUserFile(t *testing.T) {
	templates := LoadTemplates(Sources{Root: t.TempDir()})
	if len(templates) != 1 || templates[0].Name != "super" {
		t.Fatalf("templates = %+v, want built-in super", templates)
	}
	got := ExpandTemplate(templates[0], "build a parser")
	for _, want := range []string{"build a parser", "can_delegate: true", "leads", "workers", "default agent routing"} {
		if !strings.Contains(got, want) {
			t.Errorf("expanded /super missing %q: %s", want, got)
		}
	}
	if strings.Contains(got, "$ARGUMENTS") {
		t.Errorf("expanded /super retained placeholder: %s", got)
	}
}

func TestLoadTemplatesPrefersUserSuper(t *testing.T) {
	root := t.TempDir()
	prompts := filepath.Join(root, "prompts")
	if err := os.Mkdir(prompts, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prompts, "super.md"), []byte("My task: $ARGUMENTS"), 0600); err != nil {
		t.Fatal(err)
	}
	templates := LoadTemplates(Sources{Root: root})
	if len(templates) != 1 || templates[0].Name != "super" {
		t.Fatalf("templates = %+v, want one user super", templates)
	}
	if got := ExpandTemplate(templates[0], "ship this"); got != "My task: ship this" {
		t.Errorf("expanded /super = %q, want user template", got)
	}
}

func TestLoadTemplatesPrefersExtraPromptSuper(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "super.md"), []byte("Extra: $ARGUMENTS"), 0600); err != nil {
		t.Fatal(err)
	}
	templates := LoadTemplates(Sources{ExtraPromptDirs: []string{dir}})
	if len(templates) != 1 || templates[0].Name != "super" {
		t.Fatalf("templates = %+v, want one extra super", templates)
	}
	if got := ExpandTemplate(templates[0], "ship this"); got != "Extra: ship this" {
		t.Errorf("expanded /super = %q, want extra template", got)
	}
}
