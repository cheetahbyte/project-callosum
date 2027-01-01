package main

import "strings"

// extEditResult is what the external editor left: the saved text, or why
// the prompt stays as it was. remote names the sandbox an attached client
// ran for instead of an editor.
type extEditResult struct {
	remote string
	text   string
	err    error
}

// editorCommand is the command line that edits a file: VISUAL, or EDITOR
// when VISUAL is unset or blank. Empty when neither is set.
func editorCommand(getenv func(string) string) string {
	for _, name := range []string{"VISUAL", "EDITOR"} {
		if v := strings.TrimSpace(getenv(name)); v != "" {
			return v
		}
	}
	return ""
}

// editedText is the saved file as the prompt takes it: line endings as
// newlines, and without the newlines that editors add at the end.
func editedText(b []byte) string {
	return strings.TrimRight(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
}
