package codemode

import (
	"strings"
	"testing"
	"time"
)

func TestParseOptions(t *testing.T) {
	def := Options{MaxOutputTokens: 10000}
	for _, code := range []string{"text(1)", "", "# options: {}\ntext(1)", "// @options: {\"timeout_ms\": 5}\ntext(1)", "return 1\n# @options: {\"timeout_ms\": 5}"} {
		if o, err := ParseOptions(code); err != nil || o != def {
			t.Errorf("%q: %+v %v", code, o, err)
		}
	}
	o, err := ParseOptions("# @options: {\"max_output_tokens\": 500, \"timeout_ms\": 2000}\ntext(1)")
	if err != nil || o != (Options{500, 2 * time.Second}) {
		t.Errorf("full: %+v %v", o, err)
	}
	bad := map[string]string{
		`# @options: {"max_output_tokens": 99}`:     "between 100 and 100000",
		`# @options: {"max_output_tokens": 100001}`: "between 100 and 100000",
		`# @options: {"timeout_ms": 99}`:            "timeout_ms",
		`# @options: {nope`:                         "invalid @options line:",
	}
	for code, want := range bad {
		_, err := ParseOptions(code)
		if err == nil || !strings.HasPrefix(err.Error(), "invalid @options line:") || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", code, err)
		}
	}
}
