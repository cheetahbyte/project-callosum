package subagent

import (
	"reflect"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
)

type childTestSink func(core.Event)

func (s childTestSink) Emit(e core.Event) { s(e) }

func TestChildSinkRawEventsPreserveBookkeeping(t *testing.T) {
	for _, raw := range []bool{false, true} {
		m := &Manager{}
		c := &child{id: "child-123"}
		var forwarded []core.Event
		var wakes int
		m.o.Wake = func() { wakes++ }
		m.o.Sink = childTestSink(func(e core.Event) { forwarded = append(forwarded, e) })
		if raw {
			m.o.Event = func(id string, e core.Event) {
				_ = m.Running() // The callback must not hold the manager mutex.
				if id != c.id {
					t.Errorf("child id = %q, want %q", id, c.id)
				}
				forwarded = append(forwarded, e)
			}
		}
		s := childSink{m: m, c: c, prefix: "child: "}
		parent, nested := core.Block{CallID: "p"}, core.Block{CallID: "p.1"}
		start := core.Event{Kind: core.EvToolStart, Call: &parent}
		s.Emit(start)
		batch := []core.Event{
			{Kind: core.EvToolStart, Call: &nested, Parent: "p"},
			{Kind: core.EvToolEnd, Call: &nested, Parent: "p"},
			{Kind: core.EvAssistant, Message: &core.Message{Role: core.RoleAssistant, Blocks: []core.Block{{Type: core.BlockText, Text: "answer"}}}},
			{Kind: core.EvRetry, Text: "retry", Delay: time.Second},
		}
		for _, e := range batch {
			s.Emit(e)
		}
		if c.toolUses != 2 || c.lastCall != &parent || c.runText != "answer" || wakes != 2 {
			t.Errorf("raw=%v: bookkeeping lost: tools=%d lastCall=%v text=%q wakes=%d", raw, c.toolUses, c.lastCall, c.runText, wakes)
		}
		end := core.Event{Kind: core.EvToolEnd, Call: &parent}
		s.Emit(end)
		if c.lastCall != nil || wakes != 3 {
			t.Errorf("raw=%v: top-level call did not clear and wake", raw)
		}
		want := []core.Event{{Kind: core.EvRetry, Text: "child: retry"}}
		if raw {
			want = append(append([]core.Event{start}, batch...), end)
		}
		if !reflect.DeepEqual(forwarded, want) {
			t.Errorf("raw=%v: forwarded %+v, want %+v", raw, forwarded, want)
		}
	}
}
