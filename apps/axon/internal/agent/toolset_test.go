package agent

import (
	"slices"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

func TestModelToolsKeepNestedAndRestrictedAlternatives(t *testing.T) {
	names := func(specs []core.ToolSpec) []string {
		var out []string
		for _, s := range specs {
			out = append(out, s.Name)
		}
		return out
	}
	var base []core.Tool
	for _, name := range []string{"fetch_content", "ls", "multi_grep", "web_search"} {
		base = append(base, funcTool{name: name})
	}
	var ts Toolset
	ts.Build(base, nil, nil)
	want := []string{"fetch_content", "ls", "multi_grep", "web_search"}
	if got := names(ts.Specs()); !slices.Equal(got, want) {
		t.Fatalf("restricted tools: %v", got)
	}
	base = append(base, funcTool{name: "bash"}, funcTool{name: "grep"})
	ts.Build(base, nil, nil)
	a := Agent{o: Options{Tools: ts.Tools()}}
	for _, specs := range [][]core.ToolSpec{ts.Specs(), a.specs()} {
		if got := names(specs); !slices.Equal(got, []string{"bash", "grep"}) {
			t.Errorf("model tools: %v", got)
		}
	}
	nested := names(a.Specs())
	for _, name := range want {
		if !slices.Contains(nested, name) {
			t.Errorf("missing nested tool %s", name)
		}
	}
}
