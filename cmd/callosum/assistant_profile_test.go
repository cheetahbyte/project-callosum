package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAssistantProfileCLI(t *testing.T) {
	dir, data := workspace(t)
	home := t.TempDir()
	env := []string{"CALLOSUM_HOME=" + data, "HOME=" + home}
	created, createDiag, createCode := runChild(t, dir, env, "assistant", "create", "reviewer")
	if createCode != 0 {
		t.Fatalf("create: status %d, stdout %q, stderr %q", createCode, created, createDiag)
	}
	id := field(t, created, "assistant=")

	profile := func(stdin, want string, args ...string) {
		t.Helper()
		out, diag, code := runPiped(t, dir, env, stdin, append([]string{"assistant", "profile", id}, args...)...)
		if code != 0 || diag != "" {
			t.Fatalf("profile %v: status %d, stdout %q, stderr %q", args, code, out, diag)
		}
		var got, expected map[string]any
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("profile response is not a JSON object: %q: %v", out, err)
		}
		if err := json.Unmarshal([]byte(want), &expected); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, expected) {
			t.Fatalf("profile %v: got %s, want %s", args, out, want)
		}
	}
	const empty = `{"instructions":"","skills":[],"available":[]}`
	profile("", empty)
	skill := func(root, name, content string) {
		t.Helper()
		path := filepath.Join(root, ".agents", "skills", name)
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(path, "SKILL.md"), content)
	}
	skill(home, "review", "---\nname: review\ndescription: Review changes\n---\nReview the diff.\n")
	skill(home, "broken", "No frontmatter.\n")
	skill(home, "tidy", "---\nname: tidy\ndescription: Tidy up\n---\nKeep changes focused.\n")
	skill(dir, "project-only", "---\nname: project-only\ndescription: Project skill\n---\nReview the project.\n")

	const saved = `{"instructions":"Review carefully.\nBe concise.","skills":["review"],"available":["review","tidy"]}`
	profile(`{"instructions":"Review carefully.\nBe concise.","skills":["review"]}`, saved, "--set")
	profile("", saved)

	nameOut, nameDiag, nameCode := runPiped(t, dir, env, "", "assistant", "profile", "reviewer")
	if nameCode == 0 || nameOut != "" || nameDiag == "" {
		t.Fatalf("name should not resolve: status %d, stdout %q, stderr %q", nameCode, nameOut, nameDiag)
	}
	const private = "private replacement text"
	for _, input := range []string{
		`{"instructions":"` + private + `","skills":[]} {}`,
		`{"instructions":"` + private + `","skills":[],"available":[]}`,
		`{"instructions":"` + private + `","skills":null}`,
	} {
		out, diag, code := runPiped(t, dir, env, input, "assistant", "profile", id, "--set")
		if code != 2 || out != "" || diag == "" || strings.Contains(diag, private) {
			t.Fatalf("invalid replacement: status %d, stdout %q, stderr %q", code, out, diag)
		}
	}
	profile("", saved)

	const cleared = `{"instructions":"","skills":[],"available":["review","tidy"]}`
	profile(`{"instructions":"","skills":[]}`, cleared, "--set")
	profile("", cleared)
}
