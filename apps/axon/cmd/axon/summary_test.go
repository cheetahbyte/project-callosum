package main

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestMainArgumentSummaries(t *testing.T) {
	cases := []struct {
		name, args, want string
	}{
		{"ask_user_question", `{"questions":[{"question":"Which fruit?","header":"Fruit","options":[]}]}`, "Which fruit?"},
		{"ask_user_question", `{"questions":[{"question":"Which fruit?","header":"Fruit"},{"question":"Which size?","header":"Size"},{"question":"Q3","header":"Three"}]}`, "Which fruit? (+2 more)"},
		{"ask_user_question", `{"questions":[{"question":" ","header":"Fruit"}]}`, "Fruit"},
		{"mcp", `{"search":"github"}`, `search "github"`},
		{"mcp", `{"search":""}`, `search ""`},
		{"mcp", `{"describe":true,"server":"gh","tool":"issues"}`, "describe gh/issues"},
		{"mcp", `{"server":"gh","tool":"issues","args":{"a":1}}`, "gh/issues"},
		{"read", `{"path":"a.go"}`, "a.go"},
	}
	for _, c := range cases {
		if got := mainArgument(c.name, json.RawMessage(c.args)); got != c.want {
			t.Errorf("%s %s = %q, want %q", c.name, c.args, got, c.want)
		}
	}
}

func TestPreviewRowsCollapsesBlankRowsBeforeStatus(t *testing.T) {
	cases := []struct {
		text    string
		isError bool
		want    []string
	}{
		{"oops\n\n\nCommand exited with code 3", true, []string{"oops", "", "Command exited with code 3"}},
		{"oops\n\nCommand exited with code 3", true, []string{"oops", "", "Command exited with code 3"}},
		{"(no output)\n\nCommand exited with code 4", true, []string{"(no output)", "", "Command exited with code 4"}},
		{"Command exited with code 4", true, []string{"Command exited with code 4"}},
		{"a\n\n\nb", false, []string{"a", "", "", "b"}},
	}
	for _, c := range cases {
		if got := previewRows(c.text, c.isError); !slices.Equal(got, c.want) {
			t.Errorf("previewRows(%q, %v) = %q, want %q", c.text, c.isError, got, c.want)
		}
	}
}
