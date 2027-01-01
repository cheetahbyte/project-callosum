package codemode

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type commandHost struct {
	noopHost
	commands []string
}

func (*commandHost) Tools() []string { return []string{"bash"} }
func (h *commandHost) Call(_ context.Context, _ string, args json.RawMessage) (json.RawMessage, error) {
	var a struct{ Command string }
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, err
	}
	h.commands = append(h.commands, a.Command)
	return json.RawMessage(`"ok"`), nil
}

func TestCommandEscapes(t *testing.T) {
	const command = `cd . && git remote -v && git config --local --get-regexp 'remote\..*\.(url|pushurl|gh-resolved)' `
	code := `text(tools.bash({'command':"""` + command + `"""}))`
	h := &commandHost{}
	out, _ := New().Run(t.Context(), code, Options{}, h)
	if out.Err != "" || len(h.commands) != 1 || h.commands[0] != command {
		t.Fatalf("commands = %q, error = %s", h.commands, out.Err)
	}
}

func TestMixedEscapes(t *testing.T) {
	code := `# \.
text(r"é\." + "\\.\n\.\(\|" + '\s')`
	out, _ := New().Run(t.Context(), code, Options{}, noopHost{})
	if out.Err != "" || len(out.Items) != 1 || out.Items[0].Text != "é\\.\\.\n"+`\.\(\|\s` {
		t.Fatalf("output = %+v", out)
	}
}

func TestMalformedHexEscapeStillFails(t *testing.T) {
	out, _ := New().Run(t.Context(), `text("\.\xZZ")`, Options{}, noopHost{})
	if !strings.Contains(out.Err, `invalid escape sequence \xZZ`) {
		t.Fatalf("error = %q", out.Err)
	}
}
