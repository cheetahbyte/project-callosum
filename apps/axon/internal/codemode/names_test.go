package codemode

import "testing"

func TestCallable(t *testing.T) {
	for _, name := range []string{"image", "read", "grep", "find", "ls", "multi_grep", "bash", "edit", "write", "fetch_content", "web_search", "mcp__dev__search"} {
		if !Callable(name) {
			t.Errorf("Callable(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"codemode", "mcp", "ask_user_question", "context_recall", "Agent", "get_subagent_result", "steer_subagent", "ask_parent", "answer_subagent_question", "task_stop", "", "mcp_x"} {
		if Callable(name) {
			t.Errorf("Callable(%q) = true, want false", name)
		}
	}
}

func TestIdent(t *testing.T) {
	cases := map[string]string{
		"mcp__dev-radius__search": "mcp__dev_radius__search",
		"read":                    "read",
		"a.b c":                   "a_b_c",
	}
	for in, want := range cases {
		if got := Ident(in); got != want {
			t.Errorf("Ident(%q) = %q, want %q", in, got, want)
		}
	}
}
