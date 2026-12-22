package activity_test

import (
	"io"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/activity"
)

func TestActivityRedactsObviousSecrets(t *testing.T) {
	red := activity.NewRedactor("known-value-123")
	for in, want := range map[string]string{ //nolint:gosec // G101: made-up secrets to hide
		`PASSWORD=hunter2 swift test`:                   `PASSWORD=[redacted] swift test`,
		`{"api_key": "abc def", "n": 1}`:                `{"api_key": [redacted], "n": 1}`,
		`curl -H "Authorization: Basic Zm9v" x`:         `curl -H "Authorization: [redacted]" x`,
		`tool --token abc --verbose`:                    `tool --token [redacted] --verbose`,
		`curl -u me:pass https://me:pw@host/p`:          `curl -u me:[redacted] https://me:[redacted]@host/p`,
		`OPENAI_KEY='a b' run`:                          `OPENAI_KEY=[redacted] run`,
		`found ghp_abc123 and sk-proj-1`:                `found [redacted] and [redacted]`,
		`echo known-value-123 known-va`:                 `echo [redacted] [redacted]`,
		"a\n-----BEGIN RSA PRIVATE KEY-----\nMII\nmore": "a\n[redacted]",
		"MII\n-----END PRIVATE KEY-----\nb":             "[redacted]\nb",
		"\x1b[31mpass\x1b[0mword=\x1b[1mhunter2\x07":    `password=[redacted]`,
		"\x1b]0;title\x07ok\x1b[3":                      `ok`,
		"10%\r20%\r\ndone\u202e":                        "10%\n20%\ndone",
		`swift test --package-path apps/desktop`:        `swift test --package-path apps/desktop`,
		`Test Suite 'All tests' passed at 12:30:01.123`: `Test Suite 'All tests' passed at 12:30:01.123`,
	} {
		if got, cut := red.Text(in); got != want || cut {
			t.Errorf("Text(%q) = %q, %t; want %q", in, got, cut, want)
		}
	}
}

func TestActivityOutputKeepsABoundedEndWithoutPartialSecrets(t *testing.T) {
	var o activity.Output
	// The name of the secret is long gone when its value is still in reach.
	_, _ = io.WriteString(o.Stdout(), "password="+strings.Repeat("s3cret", 5000))
	if out, _, cut, _ := o.Preview(activity.Redactor{}); out != "" || !cut {
		t.Errorf("preview of an unterminated secret = %d bytes, truncated %t", len(out), cut)
	}
	_, _ = io.WriteString(o.Stdout(), "\n"+strings.Repeat("line\n", 10000)+"last")
	_, _ = io.WriteString(o.Stderr(), "warn\n")
	out, diag, cut, changed := o.Preview(activity.Redactor{})
	if !cut || !changed || diag != "warn\n" || len(out) > activity.MaxOutput || !strings.HasPrefix(out, "line\n") || !strings.HasSuffix(out, "line\nlast") {
		t.Errorf("preview %q (stderr %q), truncated %t, changed %t", out, diag, cut, changed)
	}
	if _, _, _, changed = o.Preview(activity.Redactor{}); changed {
		t.Error("silence reported as new output")
	}
}
