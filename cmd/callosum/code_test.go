package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

// codeScript counts the FIXME lines per file and prints only the counts,
// never the matching text.
const codeScript = `
hits = tools.grep("FIXME")["matches"]
tests = tools.find("*_test.go")["matches"]
print("fixme", [m["path"] for m in hits], "tests", len(tests))
print("escape", tools.read("../outside.txt")["error"])
`

// codeModel asks for one code call, then answers.
func codeModel(t *testing.T) *scripted {
	t.Helper()
	args, err := json.Marshal(map[string]string{"script": codeScript})
	if err != nil {
		t.Fatal(err)
	}
	return newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls("", callBlock("c", "code", string(args)))
		}
		return answer("counted", "")
	})
}

const wantCodeResult = "fixme [\"src/app.go\"] tests 1\nescape rejected: file tools take a path relative to the workspace; use shell for anything outside it\n"

func TestEphemeralRunShowsEachNestedCallOfAScript(t *testing.T) {
	dir, home := workspace(t)
	searchWorkspace(t, dir)
	p := codeModel(t)
	p.setenv(t)
	var out, diag bytes.Buffer
	if code := run([]string{"--ephemeral", "--timeout", "20s", "count the fixmes"}, &out, &diag); code != 0 || out.String() != "counted" {
		t.Fatalf("status %d stdout %q stderr %q", code, out.String(), diag.String())
	}
	if m := lastMessage(p.requests()[1]); m.IsError || m.Blocks[0].Text != wantCodeResult {
		t.Fatalf("code result = %+v", m)
	}
	lines := strings.Split(diag.String(), "\n")
	parent := " parent=" + field(t, lineFor(t, lines, "request=", "tool=code phase=started"), "operation=")
	wantParts(t, lineFor(t, lines, "request=", "tool=grep phase=finished"), parent, "outcome=ok")
	wantParts(t, lineFor(t, lines, "request=", "tool=find phase=finished"), parent, "outcome=ok")
	wantParts(t, lineFor(t, lines, "request=", "tool=read phase=finished"), parent, "outcome=rejected")
	if strings.Contains(lineFor(t, lines, "request=", "tool=code phase=finished outcome=ok"), "parent=") {
		t.Errorf("the code operation has a parent: %q", diag.String())
	}
	wantParts(t, lineFor(t, lines, "run=", "outcome=completed"), "calls=1", "nested_calls=3")
	for _, private := range []string{"FIXME", "tools.grep", "handle the empty case", "outside.txt"} {
		if strings.Contains(diag.String(), private) {
			t.Errorf("progress leaks %q: %q", private, diag.String())
		}
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatalf("ephemeral code run touched the data directory: %v", err)
	}
}

func TestDurableRunRecordsNestedCallsAndResumesWithTheScriptResultOnly(t *testing.T) {
	dir, home := workspace(t)
	searchWorkspace(t, dir)
	p := codeModel(t)
	p.setenv(t)
	startCurrentWorkspaceHost(t)
	var out, diag bytes.Buffer
	if code := run([]string{"--retain-context", "--timeout", "20s", "count the fixmes"}, &out, &diag); code != 0 || out.String() != "counted" {
		t.Fatalf("status %d stdout %q stderr %q", code, out.String(), diag.String())
	}
	conv, runID := field(t, diag.String(), "conversation="), field(t, diag.String(), "run=")
	lines := workLines(t, dir, home, runID)
	codeLine := lineFor(t, lines, "operation ", `call="c"`)
	wantParts(t, codeLine, "tool=code decision=allowed", "outcome=ok effect=none")
	parent := " parent=" + strings.Fields(codeLine)[1]
	wantParts(t, lineFor(t, lines, "operation ", "tool=grep"), "decision=allowed", "outcome=ok effect=none", parent)
	wantParts(t, lineFor(t, lines, "operation ", "tool=find"), "decision=allowed", "outcome=ok effect=none", parent)
	wantParts(t, lineFor(t, lines, "operation ", "tool=read"), "decision=rejected", "outcome=rejected effect=none", parent)
	lineFor(t, lines, "call position=0 ", `tool=code state=confirmed`)
	var callLines int
	for _, l := range lines {
		if strings.HasPrefix(l, "call position=") {
			callLines++
		}
	}
	if callLines != 1 {
		t.Errorf("%d reply calls in\n%s", callLines, strings.Join(lines, "\n"))
	}

	// Retention keeps what the model was sent: the script and what it
	// printed, never a nested result.
	var saved strings.Builder
	data := os.DirFS(home)
	err := fs.WalkDir(data, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&fs.ModeSocket != 0 {
			return err
		}
		b, err := fs.ReadFile(data, path)
		saved.Write(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(saved.String(), `fixme [\"src/app.go\"]`) && !strings.Contains(saved.String(), `fixme ["src/app.go"]`) {
		t.Error("the retained script result is not saved")
	}
	if strings.Contains(saved.String(), "handle the empty case") {
		t.Error("a nested result was saved")
	}

	// A follow-up resends the code call and its result, and nothing nested.
	out.Reset()
	diag.Reset()
	if code := run([]string{"--timeout", "20s", "resume", conv, "and now?"}, &out, &diag); code != 0 || out.String() != "counted" {
		t.Fatalf("follow-up: status %d stdout %q stderr %q", code, out.String(), diag.String())
	}
	var names, results []string
	for _, m := range p.requests()[2].Messages {
		for _, b := range m.Blocks {
			if b.Name != "" {
				names = append(names, b.Name)
			}
		}
		if m.Role == "tool" {
			results = append(results, m.Blocks[0].Text)
		}
	}
	if !slices.Equal(names, []string{"code"}) || !slices.Equal(results, []string{wantCodeResult}) {
		t.Fatalf("follow-up resent calls %v with results %q", names, results)
	}
}
