package codemode

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	sessionlog "github.com/cheetahbyte/axon/internal/session"
)

type noopHost struct{}

func (noopHost) Tools() []string { return nil }
func (noopHost) Call(context.Context, string, json.RawMessage) (json.RawMessage, error) {
	return nil, nil
}
func (noopHost) Batch(context.Context, []core.NestedCall) []CallResult { return nil }
func (noopHost) Search(context.Context, string, string, int) (json.RawMessage, error) {
	return nil, nil
}
func (noopHost) Describe(context.Context, string) (json.RawMessage, error) { return nil, nil }
func (noopHost) DescribeNamespace(context.Context, string) (string, error) { return "", nil }
func (noopHost) Load(string) (json.RawMessage, bool)                       { return nil, false }

func TestReModule(t *testing.T) {
	eng := New()
	code := `
m = re.search(r"err: (\w+)", "ok err: timeout done")
text(json.encode(m))
text(json.encode(re.findall(r"\d+", "a1 b22 c333")))
text(re.sub(r"\s+", "-", "a  b\tc"))
text(json.encode(re.split(r"[,;]+", "x,y;;z")))
`
	out, _ := eng.Run(t.Context(), code, Options{}, noopHost{})
	if out.Err != "" {
		t.Fatalf("unexpected error: %s", out.Err)
	}
	rendered, _, _ := Render(out, defaultMaxOutputTokens)
	for _, want := range []string{`["err: timeout","timeout"]`, `["1","22","333"]`, "a-b-c", `["x","y","z"]`} {
		if !strings.Contains(rendered, want) {
			t.Errorf("output missing %q:\n%s", want, rendered)
		}
	}
}

func TestToolReturnsIsErrorOnScriptFailure(t *testing.T) {
	log := sessionlog.Create(t.TempDir(), t.TempDir(), "")
	tl := NewTool(New(), log, nil)
	res := tl.Run(t.Context(), core.ToolEnv{}, json.RawMessage(`{"code":"1 / 0"}`))
	if !res.IsError {
		t.Fatalf("expected IsError=true on runtime error, got %+v", res)
	}
	if !strings.HasPrefix(res.Detail, "Script error (script): ") || strings.Contains(res.Detail, "Script failed") {
		t.Errorf("Detail = %q, want the script error", res.Detail)
	}
	ok := tl.Run(t.Context(), core.ToolEnv{}, json.RawMessage(`{"code":"text('hi')"}`))
	if ok.Detail != "" {
		t.Errorf("success Detail = %q, want empty", ok.Detail)
	}
	if ok.IsError {
		t.Fatalf("expected IsError=false on success, got %+v", ok)
	}
}
