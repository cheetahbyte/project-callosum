package codemode

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const charsPerToken = 4

// Item is a text or image value emitted by a script.
type Item struct {
	Text  string
	Image []byte
	Mime  string
}

// Output contains a script's results, console messages, and execution status.
type Output struct {
	Items   []Item
	Console []string
	Err     string // "" on success
	Kind    string // "script", "timeout", "aborted"
	Wall    time.Duration
}

// Render builds the tool result text of the spec's Result format and reports
// the full text when it was cut, for the caller to store.
func Render(o Output, maxTokens int) (text string, full string, cut bool) {
	var texts []string
	images := 0
	for _, it := range o.Items {
		if len(it.Image) > 0 {
			images++
			continue
		}
		texts = append(texts, it.Text)
	}
	var body strings.Builder
	switch {
	case len(texts) == 0 && images == 0:
		body.WriteString("(none)")
	case len(texts) == 0:
		body.WriteString("(no text)")
	case len(texts) == 1:
		body.WriteString(texts[0])
	default:
		for i, t := range texts {
			if i > 0 {
				body.WriteByte('\n')
			}
			fmt.Fprintf(&body, "==> text %d/%d <==\n%s", i+1, len(texts), t)
		}
	}
	items := body.String()
	limit := maxTokens * charsPerToken
	shown := items
	if n := utf8.RuneCountInString(items); n > limit {
		shown = cutMiddle(items, n, limit)
		cut = true
	}

	build := func(items string) string {
		var b strings.Builder
		if o.Err != "" {
			b.WriteString("Script failed\n")
		} else {
			b.WriteString("Script completed\n")
		}
		fmt.Fprintf(&b, "Wall time %.1f seconds\nOutput:\n%s", o.Wall.Seconds(), items)
		if len(o.Console) > 0 {
			b.WriteString("\n<console_output>\n" + strings.Join(o.Console, "\n") + "\n</console_output>")
		}
		if o.Err != "" {
			fmt.Fprintf(&b, "\nScript error (%s):\n%s", o.Kind, o.Err)
		}
		return b.String()
	}
	text = build(shown)
	if !cut {
		return text, text, false
	}
	return text, build(items), true
}

func cutMiddle(s string, n, limit int) string {
	head, tail := limit/2, limit-limit/2
	runes := []rune(s)
	return string(runes[:head]) + fmt.Sprintf("\n[... %d characters cut ...]\n", n-limit) + string(runes[n-tail:])
}
