package tui

import (
	"strings"

	"github.com/cheetahbyte/axon/internal/prompt"
)

// CompleteToken is the word being completed: text[Start:End], of which
// Typed is the part before the cursor. First is set for the first word of
// the text, which may complete to any command; any other token completes
// only to a skill.
type CompleteToken struct {
	Start, End int
	Typed      string
	First      bool
}

func isSpaceByte(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }

// FindCompleteToken reports the token to complete for text with the cursor
// at the byte offset cur: the first word when the text starts with "/" and
// the cursor is inside it, or a token that starts with "/" after whitespace,
// has no second "/", lies outside code, and ends at the cursor, anywhere else.
func FindCompleteToken(text string, cur int) (CompleteToken, bool) {
	if cur < 1 || cur > len(text) {
		return CompleteToken{}, false
	}
	if strings.HasPrefix(text, "/") {
		end := strings.IndexAny(text, " \t\n\r")
		if end < 0 {
			end = len(text)
		}
		if cur <= end {
			return CompleteToken{0, end, text[:cur], true}, true
		}
	}
	if cur < len(text) && !isSpaceByte(text[cur]) || isSpaceByte(text[cur-1]) {
		return CompleteToken{}, false
	}
	start := cur
	for start > 0 && !isSpaceByte(text[start-1]) {
		start--
	}
	typed := text[start:cur]
	if start == 0 || typed[0] != '/' || strings.Contains(typed[1:], "/") || prompt.InCode(text, start) {
		return CompleteToken{}, false
	}
	return CompleteToken{start, cur, typed, false}, true
}

// FindCDToken starts the token after the first separator so completion also
// replaces the others, which /cd would take as part of a relative path.
func FindCDToken(text string, cur int) (CompleteToken, bool) {
	const start = len("/cd ")
	if cur != len(text) || len(text) <= start || !strings.HasPrefix(text, "/cd") || text[3] != ' ' && text[3] != '\t' || strings.ContainsAny(text, "\n\r") {
		return CompleteToken{}, false
	}
	typed := strings.TrimLeft(text[start:], " \t")
	name := typed[strings.LastIndexByte(typed, '/')+1:]
	if name == "" || name == "." || name == ".." || name == "~" || strings.ContainsAny(name, " \t") {
		return CompleteToken{}, false
	}
	return CompleteToken{start, len(text), typed, false}, true
}

// ApplyCompletion replaces the token in text with insert, followed by a space
// when the entry takes arguments, and returns the new text with the cursor
// after the insertion. A space that already follows the token is reused.
func ApplyCompletion(text string, tok CompleteToken, insert string, args bool) (string, int) {
	end := tok.End
	if args {
		insert += " "
		if end < len(text) && text[end] == ' ' {
			end++
		}
	}
	return text[:tok.Start] + insert + text[end:], tok.Start + len(insert)
}
