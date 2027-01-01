package agentdef

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func find(t *testing.T, defs []Definition, name string) Definition {
	t.Helper()
	for _, d := range defs {
		if d.Name == name {
			return d
		}
	}
	t.Fatalf("no definition %q in %d definitions", name, len(defs))
	return Definition{}
}

func writeDefs(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func loadOne(t *testing.T, name, text string) (Definition, []string) {
	t.Helper()
	defs, warnings := LoadDefinitions([]string{writeDefs(t, map[string]string{name: text})})
	return find(t, defs, strings.TrimSuffix(name, ".md")), warnings
}

func TestOwnerDefinitionsLoad(t *testing.T) {
	defs, warnings := LoadDefinitions([]string{"testdata/owner"})
	if len(warnings) != 0 {
		t.Fatalf("warnings: %v", warnings)
	}
	e := find(t, defs, "Explore")
	if e.Model != "openai/gpt-6-luna" || e.Thinking != "medium" || e.MaxTurns != 20 {
		t.Errorf("Explore model, thinking, turns: %q %q %d", e.Model, e.Thinking, e.MaxTurns)
	}
	if want := []string{"read", "grep", "find", "bash", "ls"}; !reflect.DeepEqual(e.Tools, want) {
		t.Errorf("Explore tools: %v", e.Tools)
	}
	if e.SkillsMode != SkillsNone || e.Append || !e.Enabled {
		t.Errorf("Explore skills %q append %v enabled %v", e.SkillsMode, e.Append, e.Enabled)
	}
	if !strings.HasPrefix(e.Body, "You investigate code without changing it.") {
		t.Errorf("Explore body starts %q", e.Body[:min(len(e.Body), 40)])
	}
	r := find(t, defs, "reviewer")
	if r.DisplayName != "Reviewer" || r.MaxTurns != 25 || r.SkillsMode != SkillsList || !reflect.DeepEqual(r.Skills, []string{"vet"}) {
		t.Errorf("reviewer: %+v", r)
	}
	if s := find(t, defs, "spec-review"); s.DisplayName != "Goldfish" {
		t.Errorf("spec-review display name %q", s.DisplayName)
	}
	if p := find(t, defs, "Plan"); p.Enabled {
		t.Error("Plan is enabled")
	}
	g := find(t, defs, "general-purpose")
	if !g.Enabled || !g.Append || !reflect.DeepEqual(g.Tools, []string{"*"}) {
		t.Errorf("general-purpose: %+v", g)
	}
}

func TestDefinitionToolForms(t *testing.T) {
	cases := []struct {
		name, frontmatter string
		want              []string
		wantNil           bool
	}{
		{"claude names", "tools: Read, Glob, MultiEdit, WebFetch", []string{"read", "find", "edit", "fetch_content"}, false},
		{"block list", "tools:\n  - read\n  - ls", []string{"read", "ls"}, false},
		{"block list at column 0", "tools:\n- read\n- ls", []string{"read", "ls"}, false},
		{"flow list", "tools: [read, ls]", []string{"read", "ls"}, false},
		{"quoted flow items", `tools: ["read", 'ls']`, []string{"read", "ls"}, false},
		{"none", "tools: none", []string{}, false},
		{"empty", "tools:", []string{}, false},
		{"all", "tools: all", []string{"*"}, false},
		{"star", `tools: "*"`, []string{"*"}, false},
		{"absent", "description: d", nil, true},
		{"unknown kept", "tools: read, Frobnicate", []string{"read", "Frobnicate"}, false},
		{"duplicates once", "tools: read, Read", []string{"read"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, warnings := loadOne(t, "x.md", "---\n"+c.frontmatter+"\n---\nbody\n")
			if len(warnings) != 0 {
				t.Fatalf("warnings: %v", warnings)
			}
			if c.wantNil {
				if d.Tools != nil {
					t.Fatalf("tools %#v, want nil", d.Tools)
				}
				return
			}
			if d.Tools == nil || !reflect.DeepEqual(d.Tools, c.want) {
				t.Fatalf("tools %#v, want %#v", d.Tools, c.want)
			}
		})
	}
}

func TestDefinitionDefaults(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	d, warnings := loadOne(t, "x.md", "just a body\n")
	if len(warnings) != 0 {
		t.Fatalf("warnings: %v", warnings)
	}
	if d.Name != "x" || d.Description != "x" || d.Append || !d.Enabled || d.SkillsMode != SkillsInherit || d.MaxTurns != 0 {
		t.Errorf("defaults: %+v", d)
	}
	if d.Body != "just a body" || filepath.Base(d.Path) != "x.md" {
		t.Errorf("body %q path %q", d.Body, d.Path)
	}

	if d, _ := loadOne(t, "x.md", "---\nprompt_mode: append\n---\n"); !d.Append {
		t.Error("prompt_mode: append did not append")
	}
	if d, _ := loadOne(t, "x.md", "---\nprompt_mode: other\n---\n"); d.Append {
		t.Error("prompt_mode: other appended")
	}
	if d, _ := loadOne(t, "x.md", "---\nskills: true\n---\n"); d.SkillsMode != SkillsInherit {
		t.Errorf("skills: true gave %q", d.SkillsMode)
	}
	if d, _ := loadOne(t, "x.md", "---\nskills: a, b\n---\n"); d.SkillsMode != SkillsList || !reflect.DeepEqual(d.Skills, []string{"a", "b"}) {
		t.Errorf("skills: a, b gave %q %v", d.SkillsMode, d.Skills)
	}
	if d, _ := loadOne(t, "x.md", "---\nskills:\n  - a\n  - b\n---\n"); d.SkillsMode != SkillsList || !reflect.DeepEqual(d.Skills, []string{"a", "b"}) {
		t.Errorf("skills block list gave %q %v", d.SkillsMode, d.Skills)
	}
	if d, _ := loadOne(t, "x.md", "---\nskills: none\n---\n"); d.SkillsMode != SkillsNone {
		t.Errorf("skills: none gave %q", d.SkillsMode)
	}
	if d, _ := loadOne(t, "x.md", "---\nenabled: false\n---\n"); d.Enabled {
		t.Error("enabled: false left enabled")
	}
	if d, w := loadOne(t, "x.md", "---\nmax_turns: 0\nextensions: false\ncolor: red\n---\n"); d.MaxTurns != 0 || len(w) != 0 {
		t.Errorf("max_turns: 0 gave %d, warnings %v", d.MaxTurns, w)
	}
	for _, v := range []string{"-1", "x"} {
		d, warnings := loadOne(t, "x.md", "---\nmax_turns: "+v+"\n---\n")
		if d.MaxTurns != 0 {
			t.Errorf("max_turns %s gave %d", v, d.MaxTurns)
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "x.md") {
			t.Errorf("max_turns %s warnings: %v", v, warnings)
		}
	}
}

func TestDefinitionOverrideOrder(t *testing.T) {
	first := writeDefs(t, map[string]string{"Explore.md": "---\ndescription: first\n---\none\n"})
	second := writeDefs(t, map[string]string{"explore.md": "---\ndescription: second\n---\ntwo\n"})
	defs, warnings := LoadDefinitions([]string{first, second})
	if len(warnings) != 0 {
		t.Fatalf("warnings: %v", warnings)
	}
	n := 0
	for _, d := range defs {
		if strings.EqualFold(d.Name, "explore") {
			n++
			if d.Name != "explore" || d.Description != "second" || d.Body != "two" {
				t.Errorf("explore: %+v", d)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d definitions named explore", n)
	}

	off := writeDefs(t, map[string]string{"general-purpose.md": "---\nenabled: false\n---\n"})
	defs, _ = LoadDefinitions([]string{off})
	if g := find(t, defs, "general-purpose"); g.Enabled {
		t.Error("general-purpose still enabled")
	}
}

func TestDefinitionNameWithColonSkipped(t *testing.T) {
	dir := writeDefs(t, map[string]string{"bad.md": "---\nname: a:b\n---\nbody\n"})
	defs, warnings := LoadDefinitions([]string{dir})
	for _, d := range defs {
		if d.Name == "a:b" || d.Name == "bad" {
			t.Errorf("loaded %q", d.Name)
		}
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "bad.md") {
		t.Errorf("warnings: %v", warnings)
	}
}

func TestDefinitionMissingDirectoryIsSilent(t *testing.T) {
	defs, warnings := LoadDefinitions([]string{filepath.Join(t.TempDir(), "none")})
	if len(warnings) != 0 || len(defs) != 1 {
		t.Errorf("defs %d warnings %v", len(defs), warnings)
	}
}
