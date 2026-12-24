package main

import (
	"strings"
	"unicode"
)

func parseSkillSubmission(draft string) (prompt, skill string, command bool) {
	text := strings.TrimSpace(draft)
	name, rest := cutSubmissionWord(text)
	if selected, ok := strings.CutPrefix(name, "/skill:"); ok {
		return strings.TrimSpace(rest), selected, true
	}
	if name != "/skill" {
		return text, "", false
	}
	skill, prompt = cutSubmissionWord(strings.TrimSpace(rest))
	return strings.TrimSpace(prompt), skill, true
}

func cutSubmissionWord(text string) (word, rest string) {
	if i := strings.IndexFunc(text, unicode.IsSpace); i >= 0 {
		return text[:i], text[i:]
	}
	return text, ""
}
