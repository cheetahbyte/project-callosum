package check

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

func evidenceGate(t *testing.T) *Gate {
	t.Helper()
	t.Setenv("AXON_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	g := NewGate(Options{})
	g.Begin(context.Background(), t.TempDir())()
	return g
}
func TestObservationsAreNumberedInArrivalOrder(t *testing.T) {
	g := evidenceGate(t)
	settle := g.Launched(core.Launch{Command: "a"})
	g.Changed("/p")
	settle(core.Outcome{Kind: core.OutcomeExit})
	e := g.evidence()
	if len(e.Commands) != 1 || e.Commands[0].Seq != 1 || e.Changes["/p"].Seq != 2 || e.Commands[0].SettleSeq != 3 || !e.Commands[0].Settled || e.Commands[0].Outcome.Kind != core.OutcomeExit || e.Started.IsZero() {
		t.Fatalf("evidence = %+v", e)
	}
	e.Commands[0].Seq = 99
	delete(e.Changes, "/p")
	again := g.evidence()
	if again.Commands[0].Seq != 1 || again.Changes["/p"].Seq != 2 {
		t.Fatal("evidence was not copied")
	}
}
func TestObservationsWithoutWorkAreIgnored(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	g := NewGate(Options{})
	settle := g.Launched(core.Launch{Command: "a"})
	g.Changed("/p")
	settle(core.Outcome{Kind: core.OutcomeExit})
	e := g.evidence()
	if len(e.Commands) != 0 || len(e.Changes) != 0 || !e.Started.IsZero() {
		t.Fatalf("evidence = %+v", e)
	}
}
func TestSettlementOfEndedWorkIsDropped(t *testing.T) {
	g := evidenceGate(t)
	settle := g.Launched(core.Launch{Command: "a"})
	g.end(Report{Result: "unchanged"}, false)
	ended := g.evidence()
	settle(core.Outcome{Kind: core.OutcomeExit})
	if got := g.evidence(); !reflect.DeepEqual(got, ended) {
		t.Fatalf("late settlement changed ended evidence: %+v", got)
	}
	g.Begin(context.Background(), t.TempDir())()
	g.Launched(core.Launch{Command: "new"})
	settle(core.Outcome{Kind: core.OutcomeExit})
	if got := g.evidence(); len(got.Commands) != 1 || got.Commands[0].Settled {
		t.Fatalf("old settlement in new work: %+v", got)
	}
}
func TestEvidenceBoundDropsOldestLaunches(t *testing.T) {
	g := evidenceGate(t)
	var first func(core.Outcome)
	for i := 1; i <= 513; i++ {
		s := g.Launched(core.Launch{Command: fmt.Sprintf("c%d", i)})
		if i == 1 {
			first = s
		}
	}
	e := g.evidence()
	if len(e.Commands) != 512 || e.Commands[0].Launch.Command != "c2" || !e.Incomplete {
		t.Fatalf("count %d first %+v incomplete %v", len(e.Commands), e.Commands[0], e.Incomplete)
	}
	first(core.Outcome{Kind: core.OutcomeExit})
	if got := g.evidence(); !reflect.DeepEqual(got, e) {
		t.Fatal("settlement of evicted command changed evidence")
	}
	g.end(Report{Result: "unchanged"}, false)
	g.Begin(context.Background(), t.TempDir())()
	for i := 1; i <= 70; i++ {
		g.Launched(core.Launch{Command: fmt.Sprintf("%04d", i) + strings.Repeat("x", 4092)})
	}
	e = g.evidence()
	if len(e.Commands) != 64 || e.Commands[0].Seq != 7 || !e.Incomplete {
		t.Fatalf("count %d first %+v incomplete %v", len(e.Commands), e.Commands[0], e.Incomplete)
	}
}
func TestLongCommandTextIsCutAndMatchesNothing(t *testing.T) {
	g := evidenceGate(t)
	text := strings.Repeat("x", 5000)
	g.Launched(core.Launch{Command: text})
	e := g.evidence()
	if len(e.Commands) != 1 || !e.Commands[0].Cut || e.Commands[0].Launch.Command != cut(text, 4096) || !strings.HasSuffix(e.Commands[0].Launch.Command, "… (904 more bytes)") {
		t.Fatalf("evidence = %+v", e)
	}
	if got := cut("ab界z", 4); got != "ab… (4 more bytes)" {
		t.Fatalf("rune cut = %q", got)
	}
}
