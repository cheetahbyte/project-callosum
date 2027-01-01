package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

func mainArgument(name string, args json.RawMessage) string { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	switch name {
	case "ask_user_question":
		if s, ok := questionSummary(args); ok {
			return s
		}
	case "multi_grep":
		var a struct {
			Patterns []string `json:"patterns"`
		}
		if json.Unmarshal(args, &a) == nil && len(a.Patterns) > 0 {
			return firstLine(strings.Join(a.Patterns, " | "))
		}
	case "mcp":
		if s, ok := mcpSummary(args); ok {
			return firstLine(s)
		}
	case "codemode":
		var a struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(args, &a) == nil {
			for _, line := range strings.Split(a.Code, "\n") {
				if t := strings.TrimSpace(line); t != "" && !strings.HasPrefix(t, "#") {
					return t
				}
			}
		}
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(args, &fields) == nil {
		for _, k := range []string{"query", "path", "command", "pattern", "description", "agent_id", "question_id", "handle"} {
			var v string
			if json.Unmarshal(fields[k], &v) == nil && v != "" {
				return firstLine(v)
			}
		}
	}
	return firstLine(string(args))
}

func questionSummary(args json.RawMessage) (string, bool) {
	var a struct {
		Questions []struct {
			Question string `json:"question"`
			Header   string `json:"header"`
		} `json:"questions"`
	}
	if json.Unmarshal(args, &a) != nil || len(a.Questions) == 0 {
		return "", false
	}
	q := a.Questions[0]
	s := strings.TrimSpace(q.Question)
	if s == "" {
		s = strings.TrimSpace(q.Header)
	}
	if s == "" {
		return "", false
	}
	s = firstLine(s)
	if n := len(a.Questions) - 1; n > 0 {
		s += fmt.Sprintf(" (+%d more)", n)
	}
	return s, true
}

func mcpSummary(args json.RawMessage) (string, bool) {
	var a struct {
		Search   *string         `json:"search"`
		Describe json.RawMessage `json:"describe"`
		Server   string          `json:"server"`
		Tool     string          `json:"tool"`
	}
	if json.Unmarshal(args, &a) != nil {
		return "", false
	}
	target := a.Tool
	if a.Server != "" {
		target = a.Server + "/" + a.Tool
	}
	var describeName string
	describe := string(a.Describe) == "true"
	if json.Unmarshal(a.Describe, &describeName) == nil && describeName != "" {
		describe = true
		if a.Tool == "" {
			target = describeName
		}
	}
	switch {
	case a.Search != nil:
		return "search " + strconv.Quote(*a.Search), true
	case describe:
		return "describe " + target, true
	case a.Tool != "":
		return target, true
	}
	return "", false
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	if r := []rune(s); len(r) > 100 {
		s = string(r[:100]) + "…"
	}
	return s
}
