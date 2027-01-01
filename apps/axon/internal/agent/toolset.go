package agent

import (
	"slices"
	"sort"

	"github.com/cheetahbyte/axon/internal/core"
)

// Toolset assembles the tools of one agent. Specs may be handed out before
// Build runs, so that a context manager made earlier reads the final list.
type Toolset struct {
	tools []core.Tool
	specs []core.ToolSpec
}

// Build declares codemode, when codemode is non-nil, against base only, adds it
// and extra, and sorts the tools by name so the prompt prefix stays stable.
func (t *Toolset) Build(base []core.Tool, codemode func(specs []core.ToolSpec) core.Tool, extra []core.Tool) {
	tools := append([]core.Tool(nil), base...)
	if codemode != nil {
		tools = append(tools, codemode(specsOf(base)))
	}
	tools = append(tools, extra...)
	sort.Slice(tools, func(i, j int) bool { return tools[i].Spec().Name < tools[j].Spec().Name })
	t.tools, t.specs = tools, modelSpecs(tools)
}

// Tools returns the tools in the set.
func (t *Toolset) Tools() []core.Tool { return t.tools }

// Specs returns the model-facing specifications for the tools in the set.
func (t *Toolset) Specs() []core.ToolSpec { return t.specs }

// WritesFiles reports whether any tool writes files.
func (t *Toolset) WritesFiles() bool {
	for _, tool := range t.tools {
		if _, ok := tool.(core.FileWriter); ok {
			return true
		}
	}
	return false
}

// toolSnapshot is the tools of one model request under Options.Snapshot.
type toolSnapshot struct {
	tools map[string]core.Tool
	specs []core.ToolSpec
}

// takeSnapshot reads Options.Snapshot for the next request and returns its specs.
func (a *Agent) takeSnapshot() []core.ToolSpec {
	tools := a.o.Snapshot()
	s := &toolSnapshot{tools: make(map[string]core.Tool, len(tools)), specs: specsOf(tools)}
	for _, t := range tools {
		s.tools[t.Spec().Name] = t
	}
	a.snap.Store(s)
	return s.specs
}

// tool looks name up among the tools of the current request.
func (a *Agent) tool(name string) (core.Tool, bool) {
	if a.o.Snapshot == nil {
		t, ok := a.tools[name]
		return t, ok
	}
	if s := a.snap.Load(); s != nil {
		t, ok := s.tools[name]
		return t, ok
	}
	return nil, false
}

func specsOf(tools []core.Tool) []core.ToolSpec {
	specs := make([]core.ToolSpec, len(tools))
	for i, t := range tools {
		specs[i] = t.Spec()
	}
	return specs
}

// modelSpecs omits redundant local schemas without changing the tools available
// to codemode. A restricted child may lack the replacement; host snapshots are
// client-defined and do not use this policy.
func modelSpecs(tools []core.Tool) []core.ToolSpec {
	specs := specsOf(tools)
	var bash, grep bool
	for _, s := range specs {
		switch s.Name {
		case "bash":
			bash = true
		case "grep":
			grep = true
		}
	}
	return slices.DeleteFunc(specs, func(s core.ToolSpec) bool {
		switch s.Name {
		case "ls", "web_search", "fetch_content":
			return bash
		case "multi_grep":
			return grep
		}
		return false
	})
}
