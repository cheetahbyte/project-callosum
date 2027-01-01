package codemode

import (
	"context"
	"strings"
	"unicode/utf8"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// Only retry compilation, never execution: scripts can call tools with side effects.
func compileScript(ctx context.Context, code string, defined func(string) bool) (*starlark.Program, error) {
	const maxRepairs = 32 // bound repeated parsing of malformed input
	for n := 0; ; n++ {
		_, prog, err := starlark.SourceProgramOptions(&fileOptions, scriptFile, code, defined)
		se, ok := err.(syntax.Error)
		if !ok || n >= maxRepairs || ctx.Err() != nil {
			return prog, err
		}
		fixed := preserveEscape(code, se)
		if fixed == code {
			return nil, err
		}
		code = fixed
	}
}

// Starlark reports the opening quote, not the offending backslash. Find
// the first unpaired occurrence of the rejected escape in that literal.
func preserveEscape(code string, se syntax.Error) string {
	char, ok := strings.CutPrefix(se.Msg, `invalid escape sequence \`)
	if !ok || len(char) != 1 || char[0] >= utf8.RuneSelf {
		return code // leave malformed hex, Unicode and octal escapes alone
	}
	rest := code
	for line := int32(1); line < se.Pos.Line; line++ {
		_, rest, _ = strings.Cut(rest, "\n")
	}
	for col := int32(1); col < se.Pos.Col; col++ {
		_, size := utf8.DecodeRuneInString(rest)
		rest = rest[size:]
	}
	if len(rest) == 0 || (rest[0] != '\'' && rest[0] != '"') {
		return code
	}
	for {
		_, tail, found := strings.Cut(rest, `\`)
		if !found || tail == "" {
			return code
		}
		if tail[0] == char[0] {
			return code[:len(code)-len(tail)] + `\` + tail
		}
		rest = tail[1:]
	}
}
