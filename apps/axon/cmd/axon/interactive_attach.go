package main

import (
	"fmt"
	"strings"

	"github.com/cheetahbyte/axon/internal/attach"
	"github.com/cheetahbyte/axon/internal/core"
)

// queueLabel is the one-line form of a queued message.
func queueLabel(in core.QueuedMessage) string {
	return strings.Join(strings.Fields(attach.WithImageMarkers(in.Display, len(in.DisplayImages))), " ")
}

// clipResult is what reading the clipboard found.
type clipResult struct {
	img core.Image
	err error
}

// pasteFailureHint says why the first pasted image failed to attach and
// counts the others that failed, or is empty when none failed.
func pasteFailureHint(failed []string) string {
	if len(failed) == 0 {
		return ""
	}
	hint := sentence(failed[0])
	if len(failed) > 1 {
		hint += fmt.Sprintf(" (+%d more)", len(failed)-1)
	}
	return hint
}

func sentence(s string) string {
	s = cleanLine(s)
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
