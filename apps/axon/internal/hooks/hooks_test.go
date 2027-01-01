package hooks

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestMatch(t *testing.T) {
	cases := []struct {
		matcher, value string
		want           bool
	}{
		{"", "Bash", true},
		{"*", "x", true},
		{"Edit|Write", "Write", true},
		{"Edit, Write", "Edit", true},
		{"Edit", "NotebookEdit", false},
		{"Edit.*", "NotebookEdit", true},
		{"^Edit$", "NotebookEdit", false},
		{"(", "(", false},
	}
	for _, c := range cases {
		if got := Match(c.matcher, c.value); got != c.want {
			t.Errorf("Match(%q, %q) = %v, want %v", c.matcher, c.value, got, c.want)
		}
	}
}

func TestMatchIf(t *testing.T) {
	cwd := "/work"
	cases := []struct {
		rule, tool string
		input      map[string]any
		want       bool
	}{
		{"Bash(git *)", "Bash", map[string]any{"command": "cd x && git push"}, true},
		{"Bash(git *)", "Bash", map[string]any{"command": "ls"}, false},
		{"Bash(git *)", "Bash", map[string]any{"command": "echo $(whoami)"}, true},
		{"Bash(git *)", "Bash", map[string]any{"command": "FOO=1 git status"}, true},
		{"Edit(*.go)", "Edit", map[string]any{"file_path": cwd + "/a/b.go"}, true},
		{"Edit(a/*.go)", "Edit", map[string]any{"file_path": cwd + "/a/b.go"}, true},
		{"Edit(*.go)", "Edit", map[string]any{"file_path": cwd + "/a/b.txt"}, false},
		{"Read", "Bash", map[string]any{"command": "ls"}, false},
		{"Bash", "Bash", map[string]any{"command": "ls"}, true},
	}
	for _, c := range cases {
		if got := MatchIf(c.rule, c.tool, c.input, cwd); got != c.want {
			t.Errorf("MatchIf(%q, %q, %v) = %v, want %v", c.rule, c.tool, c.input, got, c.want)
		}
	}
}

func TestToClaudeNames(t *testing.T) {
	cwd := "/work"
	cases := []struct {
		name, args string
		wantName   string
		want       map[string]any
	}{
		{"read", `{"path":"a.txt","offset":2}`, "Read", map[string]any{"path": "a.txt", "offset": 2.0, "file_path": "/work/a.txt"}},
		{"edit", `{"path":"a.txt","edits":[{"oldText":"o","newText":"n"},{"oldText":"p","newText":"q"}]}`, "Edit", map[string]any{
			"path": "a.txt", "file_path": "/work/a.txt", "old_string": "o", "new_string": "n",
			"edits": []any{map[string]any{"oldText": "o", "newText": "n"}, map[string]any{"oldText": "p", "newText": "q"}},
		}},
		{"find", `{"pattern":"*.go"}`, "Glob", map[string]any{"pattern": "*.go"}},
		{"grep", `{"pattern":"x","ignoreCase":true}`, "Grep", map[string]any{"pattern": "x", "ignoreCase": true, "-i": true}},
		{"bash", `{"command":"x","run_in_background":true}`, "Bash", map[string]any{"command": "x", "run_in_background": true}},
		{"task_stop", `{"task_id":"bg-1"}`, "TaskStop", map[string]any{"task_id": "bg-1"}},
		{"fetch_content", `{"urls":["u1","u2"]}`, "WebFetch", map[string]any{"urls": []any{"u1", "u2"}, "url": "u1"}},
		{"web_search", `{"queries":["q"]}`, "WebSearch", map[string]any{"queries": []any{"q"}, "query": "q"}},
		{"ask_user_question", `{"questions":[]}`, "AskUserQuestion", map[string]any{"questions": []any{}}},
		{"ls", `{"path":"."}`, "ls", map[string]any{"path": "."}},
	}
	for _, c := range cases {
		name, input := ToClaude(c.name, json.RawMessage(c.args), cwd)
		if name != c.wantName || !reflect.DeepEqual(input, c.want) {
			t.Errorf("ToClaude(%s, %s) = %s %v, want %s %v", c.name, c.args, name, input, c.wantName, c.want)
		}
	}
}

func TestFromClaudeRoundTrip(t *testing.T) {
	cases := []struct {
		name    string
		args    string
		updated map[string]any
		want    string
	}{
		{"write", `{"path":"old","content":"c"}`, map[string]any{"file_path": "/x", "content": "c", "path": "old"}, `{"content":"c","path":"/x"}`},
		{"edit", `{"path":"x","edits":[{"oldText":"o","newText":"n"},{"oldText":"p","newText":"q"}]}`, map[string]any{
			"file_path": "/x", "path": "x", "old_string": "a", "new_string": "b",
			"edits": []any{map[string]any{"oldText": "o", "newText": "n"}, map[string]any{"oldText": "p", "newText": "q"}},
		}, `{"edits":[{"newText":"b","oldText":"a"},{"newText":"q","oldText":"p"}],"path":"/x"}`},
		{"bash", `{"command":"ls"}`, map[string]any{"command": "ls", "description": "d"}, `{"command":"ls","description":"d"}`},
		{"grep", `{"pattern":"x","ignoreCase":true}`, map[string]any{"pattern": "x", "ignoreCase": true, "-i": false}, `{"ignoreCase":false,"pattern":"x"}`},
		{"bash", `{"command":"x","run_in_background":true}`, map[string]any{"command": "x", "run_in_background": true}, `{"command":"x","run_in_background":true}`},
		{"fetch_content", `{"urls":["u1","u2"]}`, map[string]any{"urls": []any{"u1", "u2"}, "url": "v"}, `{"urls":["v","u2"]}`},
		{"fetch_content", `{"url":"u"}`, map[string]any{"url": "v"}, `{"url":"v"}`},
		{"fetch_content", `{}`, map[string]any{"url": "v"}, `{"url":"v"}`},
		{"web_search", `{"queries":["q","r"]}`, map[string]any{"queries": []any{"q", "r"}, "query": "z"}, `{"queries":["z","r"]}`},
	}
	for _, c := range cases {
		got, err := FromClaude(c.name, json.RawMessage(c.args), "/work", c.updated)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != c.want {
			t.Errorf("FromClaude(%s, %v) = %s, want %s", c.name, c.updated, got, c.want)
		}
	}
	for _, name := range []string{"read", "write", "edit", "grep", "bash", "fetch_content", "web_search"} {
		args := map[string]string{
			"read":          `{"path":"a.txt","offset":2}`,
			"write":         `{"path":"a.txt","content":"c"}`,
			"edit":          `{"path":"a.txt","edits":[{"oldText":"o","newText":"n"}]}`,
			"grep":          `{"pattern":"x","ignoreCase":true}`,
			"bash":          `{"command":"x","run_in_background":true}`,
			"fetch_content": `{"urls":["u1","u2"]}`,
			"web_search":    `{"queries":["q"]}`,
		}[name]
		_, input := ToClaude(name, json.RawMessage(args), "/work")
		back, err := FromClaude(name, json.RawMessage(args), "/work", input)
		if err != nil {
			t.Fatal(err)
		}
		var want, got map[string]any
		_ = json.Unmarshal([]byte(args), &want)
		_ = json.Unmarshal(back, &got)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s round trip: %s, want %v", name, back, want)
		}
	}
}

// A hook that changes a field in one naming and echoes the other unchanged
// keeps its change, in both directions.
func TestFromClaudeKeepsTheHooksChange(t *testing.T) {
	edit := `{"path":"a","edits":[{"oldText":"o","newText":"n"}]}`
	editSent := func(changes map[string]any) map[string]any {
		m := map[string]any{"path": "a", "file_path": "/work/a", "old_string": "o", "new_string": "n",
			"edits": []any{map[string]any{"oldText": "o", "newText": "n"}}}
		for k, v := range changes {
			m[k] = v
		}
		return m
	}
	cases := []struct {
		what    string
		name    string
		args    string
		updated map[string]any
		want    string
	}{
		{"axon path", "read", `{"path":"a.txt"}`, map[string]any{"path": "b.txt", "file_path": "/work/a.txt"}, `{"path":"b.txt"}`},
		{"Claude file_path", "read", `{"path":"a.txt"}`, map[string]any{"path": "a.txt", "file_path": "/other/b.txt"}, `{"path":"/other/b.txt"}`},
		{"axon edits", "edit", edit, editSent(map[string]any{"edits": []any{map[string]any{"oldText": "o", "newText": "N"}}}),
			`{"edits":[{"newText":"N","oldText":"o"}],"path":"a"}`},
		{"Claude new_string", "edit", edit, editSent(map[string]any{"new_string": "N"}), `{"edits":[{"newText":"N","oldText":"o"}],"path":"a"}`},
		{"axon ignoreCase", "grep", `{"pattern":"x","ignoreCase":false}`, map[string]any{"pattern": "x", "ignoreCase": true, "-i": false}, `{"ignoreCase":true,"pattern":"x"}`},
		{"Claude -i", "grep", `{"pattern":"x","ignoreCase":false}`, map[string]any{"pattern": "x", "ignoreCase": false, "-i": true}, `{"ignoreCase":true,"pattern":"x"}`},
		{"axon queries", "web_search", `{"queries":["q"]}`, map[string]any{"queries": []any{"q2"}, "query": "q"}, `{"queries":["q2"]}`},
		{"axon urls", "fetch_content", `{"urls":["u1","u2"]}`, map[string]any{"urls": []any{"w1", "u2"}, "url": "u1"}, `{"urls":["w1","u2"]}`},
		{"own url next to urls", "fetch_content", `{"url":"u","urls":["u1"]}`, map[string]any{"url": "u", "urls": []any{"w1"}}, `{"url":"u","urls":["w1"]}`},
	}
	for _, c := range cases {
		got, err := FromClaude(c.name, json.RawMessage(c.args), "/work", c.updated)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != c.want {
			t.Errorf("%s: FromClaude(%s, %v) = %s, want %s", c.what, c.name, c.updated, got, c.want)
		}
	}
}

func TestInterpret(t *testing.T) {
	long := strings.Repeat("x", 10_001)
	cases := []struct {
		name                  string
		event, stdout, stderr string
		code                  int
		want                  Outcome
	}{
		{"context", "PreToolUse", `{"hookSpecificOutput":{"additionalContext":"c"}}`, "", 0, Outcome{Context: []string{"c"}}},
		{"plain start", "SessionStart", "hello\n", "", 0, Outcome{Context: []string{"hello"}}},
		{"plain tool", "PreToolUse", "hello", "", 0, Outcome{}},
		{"exit 2", "PreToolUse", "", "no\n", 2, Outcome{Block: "no"}},
		{"deny", "PreToolUse", `{"hookSpecificOutput":{"permissionDecision":"deny","permissionDecisionReason":"r"}}`, "", 0, Outcome{Block: "r"}},
		{"legacy block", "PreToolUse", `{"decision":"block","reason":"r"}`, "", 0, Outcome{Block: "r"}},
		{"stop block", "Stop", `{"decision":"block","reason":"again"}`, "", 0, Outcome{Block: "again"}},
		{"ask", "PreToolUse", `{"hookSpecificOutput":{"permissionDecision":"ask","permissionDecisionReason":"sure?"}}`, "", 0, Outcome{Ask: "sure?"}},
		{"allow", "PreToolUse", `{"hookSpecificOutput":{"permissionDecision":"allow"}}`, "", 0, Outcome{}},
		{"invalid", "SessionStart", "{oops}", "", 0, Outcome{Notices: []string{"SessionStart hook printed invalid JSON"}}},
		{"failed", "PreToolUse", "", "bad thing\nmore", 1, Outcome{Notices: []string{"PreToolUse hook failed with status 1: bad thing"}}},
		{"timed out", "PreToolUse", `{"decision":"block"}`, "x", -1, Outcome{}},
		{"continue false", "PostToolUse", `{"continue":false,"stopReason":"enough"}`, "", 0, Outcome{Stop: "enough"}},
		{"continue false default", "PostToolUse", `{"continue":false}`, "", 0, Outcome{Stop: "Stopped by hook"}},
		{"system message", "Stop", `{"systemMessage":"hi"}`, "", 0, Outcome{Notices: []string{"hi"}}},
		{"updated input", "PreToolUse", `{"hookSpecificOutput":{"updatedInput":{"command":"ls"}}}`, "", 0, Outcome{UpdatedInput: map[string]any{"command": "ls"}}},
		{"truncated", "SessionStart", long, "", 0, Outcome{Context: []string{long[:10_000] + "\n[Hook output truncated at 10000 characters]"}}},
	}
	for _, c := range cases {
		got := Interpret(c.event, c.stdout, c.stderr, c.code)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: Interpret = %+v, want %+v", c.name, got, c.want)
		}
	}
}
