package session

import (
	"fmt"
	"strings"
)

// A nested call leaves tool_nested entries in the log (KindToolNested). The
// agent writes an intent, Passed nil, before it runs a call that is not safe
// to repeat, and an outcome, Passed set, when any call ends. An intent with
// no outcome is a call that may have taken effect; a call not replay-safe
// that has no intent did not run.

// maxNestedShown bounds the ended nested calls one parent keeps; calls that
// ended past it are only counted. Unresolved calls are always kept: at most
// the calls in flight when the process stopped.
const maxNestedShown = 50

// nestedLedger is what the log knows about the nested calls of the calls of
// the last assistant message, to report it for a call with no result.
// The log resets it when a new assistant message starts.
type nestedLedger struct {
	parents map[string]*nestedCalls // by parent call id
}

type nestedCalls struct {
	calls      []nestedCall // in the order the log first saw them
	ok, failed int          // ended calls past maxNestedShown
}

type nestedCall struct {
	id, name string
	passed   *bool // nil: intent only, outcome unknown
}

// note records a tool_nested entry: Source the parent, Path the nested id,
// Text the tool name, Passed the outcome or nil for an intent.
func (n *nestedLedger) note(e Entry) {
	if e.Kind != KindToolNested || e.Source == "" || e.Path == "" {
		return
	}
	if n.parents == nil {
		n.parents = map[string]*nestedCalls{}
	}
	p := n.parents[e.Source]
	if p == nil {
		p = &nestedCalls{}
		n.parents[e.Source] = p
	}
	// An outcome usually ends one of the few calls in flight, near the end.
	for i := len(p.calls) - 1; i >= 0; i-- {
		c := &p.calls[i]
		if c.id != e.Path || c.passed != nil {
			continue
		}
		if e.Passed == nil {
			return // a repeated intent
		}
		c.passed = e.Passed
		if len(p.calls) > maxNestedShown {
			p.count(*e.Passed)
			p.calls = append(p.calls[:i], p.calls[i+1:]...)
		}
		return
	}
	if e.Passed != nil && len(p.calls) >= maxNestedShown {
		p.count(*e.Passed)
		return
	}
	p.calls = append(p.calls, nestedCall{id: e.Path, name: e.Text, passed: e.Passed})
}

func (p *nestedCalls) count(passed bool) {
	if passed {
		p.ok++
	} else {
		p.failed++
	}
}

// report describes the nested calls of parent for a parent with no saved
// result, or returns "" when the log saw none.
func (n *nestedLedger) report(parent string) string {
	p := n.parents[parent]
	if p == nil || len(p.calls) == 0 && p.ok+p.failed == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\nNested calls this call made before it stopped, by number:")
	for _, c := range p.calls {
		state := "ok"
		switch {
		case c.passed == nil:
			state = "outcome unknown"
		case !*c.passed:
			state = "error"
		}
		fmt.Fprintf(&b, "\n- %s %s: %s", strings.TrimPrefix(c.id, parent+"."), c.name, state)
	}
	if p.ok+p.failed > 0 {
		fmt.Fprintf(&b, "\n- %d more ended: %d ok, %d error", p.ok+p.failed, p.ok, p.failed)
	}
	b.WriteString("\nDo not rerun the whole call. Calls that ended ok took effect; calls that ended in an error or have an unknown outcome may have taken effect in part or in full. A call not listed did not run, or is safe to repeat. Check the current state and run only what is still missing.")
	return b.String()
}

// reset forgets every parent.
func (n *nestedLedger) reset() { n.parents = nil }
