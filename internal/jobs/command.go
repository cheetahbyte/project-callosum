package jobs

import (
	"fmt"
	"strings"
)

// ParseCommand splits a line a user typed into the argument vector of a
// job. Words are separated by spaces and tabs. Single quotes keep
// everything literally; in double quotes a backslash escapes a double quote
// or a backslash; elsewhere a backslash makes the next character literal.
// Nothing is expanded and no shell is involved: for pipelines, redirection
// or variables, name a shell as the command (sh -c '...').
func ParseCommand(line string) ([]string, error) {
	var (
		argv  []string
		word  strings.Builder
		open  bool // a word has begun, possibly empty
		quote rune // the quote that is open, or 0
	)
	runes := []rune(line)
	for i := 0; i < len(runes); i++ {
		c := runes[i]
		switch {
		case quote == 0 && (c == ' ' || c == '\t'):
			if open {
				argv = append(argv, word.String())
				word.Reset()
				open = false
			}
		case quote == 0 && (c == '\'' || c == '"'):
			quote, open = c, true
		case c == quote:
			quote = 0
		case c == '\\' && quote == 0, c == '\\' && quote == '"' && i+1 < len(runes) && (runes[i+1] == '"' || runes[i+1] == '\\'):
			if i+1 == len(runes) {
				return nil, fmt.Errorf("%w: the command ends in a backslash", ErrInvalid)
			}
			i++
			word.WriteRune(runes[i])
			open = true
		default:
			word.WriteRune(c)
			open = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("%w: a quote in the command is not closed", ErrInvalid)
	}
	if open {
		argv = append(argv, word.String())
	}
	if len(argv) == 0 || argv[0] == "" {
		return nil, fmt.Errorf("%w: no command", ErrInvalid)
	}
	return argv, nil
}
