package check

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckLine(t *testing.T) {
	tests := []struct {
		name, src, want string
		ok              bool
	}{
		{"bold", "**Check:** `./scripts/check.sh` must pass before a commit.", "./scripts/check.sh", true},
		{"list", "- Check: `make test`", "make test", true},
		{"numbered underscore", "1. __Check:__ `go test ./...`", "go test ./...", true},
		{"bold closing before colon", "**Check**: `make check`", "make check", true},
		{"underscore closing before colon", "- __Check__: `make lint`", "make lint", true},
		{"plain", "Check: `just test`", "just test", true},
		{"bold without colon", "**Check** `x`", "", false},
		{"mismatched emphasis", "**Check__: `x`", "", false},
		{"no code span", "Check: run the tests", "", false},
		{"fenced", "```\nCheck: `x`\n```", "", false},
		{"tilde fence", "~~~md\n- Check: `x`\n~~~\n", "", false},
		{"after fence", "```\nCheck: `x`\n```\nCheck: `y`", "y", true},
		{"plural", "Checks: `x`", "", false},
		{"first line wins", "Check: `a`\nCheck: `b`", "a", true},
		{"double backticks", "Check: ``echo `x` ``", "echo `x`", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Line(tt.src)
			if got != tt.want || ok != tt.ok {
				t.Fatalf("Line(%q) = %q, %v; want %q, %v", tt.src, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestFindCheck(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("AXON_HOME", filepath.Join(tmp, "home"))
	t.Setenv("HOME", tmp)
	root := filepath.Join(tmp, "root")
	shared := filepath.Join(tmp, ".agents", "AGENTS.md")
	project := filepath.Join(tmp, "p")
	sub := filepath.Join(project, "sub")
	for _, d := range []string{root, sub, filepath.Dir(shared)} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	global := filepath.Join(root, "AGENTS.md")
	local := filepath.Join(project, "AGENTS.md")
	write(shared, "# Shared rules\n\nCheck: `s`\n")
	write(global, "# Rules\n\n- **Check:** `g`\n")
	write(local, "# Project\n\n**Check:** `p` must pass.\n")

	cmd, ok := FindCheck(root, sub)
	if !ok || cmd.Text != "p" || cmd.Global || cmd.File != local {
		t.Fatalf("project: got %+v, %v", cmd, ok)
	}

	write(local, "# Project\n\nNo check here.\n")
	cmd, ok = FindCheck(root, sub)
	if !ok || cmd.Text != "g" || !cmd.Global || cmd.File != global {
		t.Fatalf("global: got %+v, %v", cmd, ok)
	}

	write(global, "# Rules\n\nNo check here.\n")
	cmd, ok = FindCheck(root, sub)
	if !ok || cmd.Text != "s" || !cmd.Global || cmd.File != shared {
		t.Fatalf("shared global: got %+v, %v", cmd, ok)
	}
}
