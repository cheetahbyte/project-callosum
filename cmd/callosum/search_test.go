package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

// searchWorkspace fills the current directory with a small project, an
// ignored dependency directory and a symlink to a directory outside it.
func searchWorkspace(t *testing.T, dir string) {
	t.Helper()
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "leak.go"), "// FIXME outside-secret\n")
	for name, content := range map[string]string{
		"src/app.go":                "package src\n\n// FIXME handle the empty case\nfunc App() {}\n",
		"src/app_test.go":           "package src\n",
		"node_modules/dep/index.go": "// FIXME dependency\n",
		"docs/notes.md":             "nothing to see\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(dir, name), content)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
}

// searchModel asks for one grep and one find, then answers with what the
// results said.
func searchModel(t *testing.T) *scripted {
	t.Helper()
	return newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls("", callBlock("g", "grep", `{"pattern":"FIXME"}`), callBlock("f", "find", `{"pattern":"*_test.go"}`))
		}
		return answer("found", "")
	})
}

// searchResults returns the grep and find results the model was sent.
func searchResults(t *testing.T, req wire.Request) (grep, find string) {
	t.Helper()
	msgs := req.Messages[len(req.Messages)-2:]
	for _, m := range msgs {
		if m.IsError || len(m.Blocks) != 1 {
			t.Fatalf("search result = %+v", m)
		}
	}
	return msgs[0].Blocks[0].Text, msgs[1].Blocks[0].Text
}

func wantSearchResults(t *testing.T, p *scripted) {
	t.Helper()
	reqs := p.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	grep, find := searchResults(t, reqs[1])
	var g struct {
		Matches []struct {
			Path string
			Line int
			Text string
		}
	}
	if err := json.Unmarshal([]byte(grep), &g); err != nil || len(g.Matches) != 1 ||
		g.Matches[0].Path != "src/app.go" || g.Matches[0].Line != 3 || g.Matches[0].Text != "// FIXME handle the empty case" {
		t.Fatalf("grep result = %s", grep)
	}
	var f struct{ Matches []struct{ Path string } }
	if err := json.Unmarshal([]byte(find), &f); err != nil || len(f.Matches) != 1 || f.Matches[0].Path != "src/app_test.go" {
		t.Fatalf("find result = %s", find)
	}
	if strings.Contains(grep+find, "outside-secret") || strings.Contains(grep, "dependency") {
		t.Fatalf("search left the workspace or entered an ignored directory: %s %s", grep, find)
	}
}

func TestEphemeralReadOnlyRunSearchesTheWorkspace(t *testing.T) {
	dir, home := workspace(t)
	searchWorkspace(t, dir)
	p := searchModel(t)
	p.setenv(t)
	var out, diag bytes.Buffer
	if code := run([]string{"--ephemeral", "--read-only", "--timeout", "5s", "find the fixme"}, &out, &diag); code != 0 || out.String() != "found" {
		t.Fatalf("status %d stdout %q stderr %q", code, out.String(), diag.String())
	}
	wantSearchResults(t, p)
	for _, tool := range []string{"grep", "find"} {
		if !strings.Contains(diag.String(), "tool="+tool+" phase=finished outcome=ok") {
			t.Errorf("no finished %s progress in %q", tool, diag.String())
		}
	}
	if strings.Contains(diag.String(), "FIXME") {
		t.Errorf("progress leaks a search pattern: %q", diag.String())
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatalf("ephemeral search run touched the data directory: %v", err)
	}
}

func TestDurableRunRecordsSearchesAndResumesWithThem(t *testing.T) {
	dir, home := workspace(t)
	searchWorkspace(t, dir)
	p := searchModel(t)
	p.setenv(t)
	var out, diag bytes.Buffer
	if code := run([]string{"--read-only", "--retain-context", "--timeout", "5s", "find the fixme"}, &out, &diag); code != 0 || out.String() != "found" {
		t.Fatalf("status %d stdout %q stderr %q", code, out.String(), diag.String())
	}
	wantSearchResults(t, p)
	conv, runID := field(t, diag.String(), "conversation="), field(t, diag.String(), "run=")
	lines := workLines(t, dir, home, runID)
	wantParts(t, lineFor(t, lines, "operation ", `call="g"`), "tool=grep decision=allowed", "outcome=ok effect=none")
	wantParts(t, lineFor(t, lines, "operation ", `call="f"`), "tool=find decision=allowed", "outcome=ok effect=none")
	lineFor(t, lines, "call position=0 ", `tool=grep state=confirmed`)

	// A follow-up in the conversation resends the searches and their results.
	out.Reset()
	diag.Reset()
	if code := run([]string{"--read-only", "--timeout", "5s", "resume", conv, "and now?"}, &out, &diag); code != 0 || out.String() != "found" {
		t.Fatalf("follow-up: status %d stdout %q stderr %q", code, out.String(), diag.String())
	}
	var names []string
	for _, m := range p.requests()[2].Messages {
		for _, b := range m.Blocks {
			if b.Name != "" {
				names = append(names, b.Name)
			}
		}
	}
	if !slices.Equal(names, []string{"grep", "find"}) {
		t.Fatalf("follow-up resent calls %v", names)
	}
}
