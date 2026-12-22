package activity

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const hidden = "[redacted]"

const (
	// secretName matches the name of a setting that holds a secret.
	secretName = `[\w.-]*(?:password|passwd|passphrase|secret|token|credential|api[_-]?key|access[_-]?key|private[_-]?key|_auth)[\w.-]*` //nolint:gosec // G101: a pattern, not a credential
	// secretValue is a quoted string, also one left open or with escaped
	// quotes, or a bare word.
	secretValue = `(?:\\"[^"]*"?|"(?:\\.|[^"\\])*"?|'[^']*'?|[^\s"',;&]+)` //nolint:gosec // G101: a pattern, not a credential
)

var (
	escapes = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*(?:[@-~]|$)|[\]PX^_][^\x07\x1b]*(?:\x07|\x1b\\|\x1b?$)|[ -/]*[0-~]|$)`)

	secrets = []struct {
		re   *regexp.Regexp
		with string
	}{
		// A key whose start or end is outside the preview.
		{regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)`), hidden},
		{regexp.MustCompile(`(?s)^.*-----END [A-Z ]*PRIVATE KEY-----`), hidden},
		{regexp.MustCompile(`(?i)((?:authorization|cookie)\\?["']?[ \t]*[:=][ \t]*)[^\n"']+`), "${1}" + hidden},
		{regexp.MustCompile(`(?i)\b(bearer[ \t]+)[\w.~+/=-]+`), "${1}" + hidden},
		{regexp.MustCompile(`(?i)(` + secretName + `\\?["']?[ \t]*[:=][ \t]*)` + secretValue), "${1}" + hidden},
		{regexp.MustCompile(`(\b[A-Z0-9_]+_KEY=)` + secretValue), "${1}" + hidden},
		{regexp.MustCompile(`(?i)(--?` + secretName + `[ \t]+)` + secretValue), "${1}" + hidden},
		{regexp.MustCompile(`((?:^|\s)(?:-u|--user)[ \t=]*["']?[^\s:"']+:)[^\s"']+`), "${1}" + hidden},
		// URL user info, also one still being written.
		{regexp.MustCompile(`(://[^/\s:@]*:)[^/\s@]+(@|$)`), "${1}" + hidden + "${2}"},
		{regexp.MustCompile(`\b(?:gh[pousr]_|github_pat_|glpat-|xox[abeoprs]-|sk-|[sr]k_(?:live|test)_|AKIA|ASIA|AIza|ya29\.|eyJ)[\w./+=-]*`), hidden},
	}
)

// Redactor makes previews of text. The zero value hides only what looks like
// a secret.
type Redactor struct{ known []string }

// NewRedactor also hides the exact non-empty values of known.
func NewRedactor(known ...string) Redactor {
	var r Redactor
	for _, k := range known {
		if k != "" {
			r.known = append(r.known, k)
		}
	}
	return r
}

// Text previews the start of a command or path.
func (r Redactor) Text(s string) (preview string, truncated bool) {
	s = r.redact(s)
	if len(s) <= MaxText {
		return s, false
	}
	cut := MaxText
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

// output previews the end of raw. With cut, raw starts inside a line whose
// beginning, and so whose meaning, is unknown: that line is left out.
func (r Redactor) output(raw []byte, cut bool) (string, bool) {
	s := string(raw)
	if cut {
		s = afterLine(s)
	}
	s, short := end(r.redact(s), MaxOutput)
	return s, cut || short
}

func (r Redactor) redact(s string) string {
	s = plain(s)
	for _, k := range r.known {
		s = strings.ReplaceAll(s, k, hidden)
		// The rest of a known secret may still be on its way.
		for n := min(len(k)-1, len(s)); n >= 4; n-- {
			if strings.HasSuffix(s, k[:n]) {
				s = s[:len(s)-n] + hidden
				break
			}
		}
	}
	for _, p := range secrets {
		s = p.re.ReplaceAllString(s, p.with)
	}
	return s
}

// plain removes terminal control sequences, and control and text-direction
// characters other than newline and tab.
func plain(s string) string {
	s = strings.ToValidUTF8(s, string(utf8.RuneError))
	s = escapes.ReplaceAllString(s, "")
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	return strings.Map(func(c rune) rune {
		switch {
		case c == '\n' || c == '\t':
			return c
		case unicode.IsControl(c), unicode.Is(unicode.Bidi_Control, c):
			return -1
		}
		return c
	}, s)
}

func afterLine(s string) string {
	_, rest, _ := strings.Cut(s, "\n")
	return rest
}
