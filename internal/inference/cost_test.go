package inference

import (
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
)

func TestRunCostSumsOnlyReportedPositiveCosts(t *testing.T) {
	cost := func(v float64) *float64 { return &v }
	usage := func(v float64) *soma.Usage { return &soma.Usage{Input: 1, Cost: v} }
	for _, tc := range []struct {
		name          string
		first, second *soma.Usage
		want          *float64
		partial       bool
	}{
		{"all priced", usage(0.25), usage(0.5), cost(0.75), false},
		{"none priced", usage(0), usage(0), nil, false},
		{"only first priced", usage(0.25), usage(0), cost(0.25), false},
		{"only second priced", usage(0), usage(0.5), cost(0.5), false},
		{"second without usage", usage(0.25), nil, cost(0.25), true},
		{"first without usage", nil, usage(0.5), cost(0.5), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call := toolReply("", callBlock("call-1", "list", `{"path":"."}`))
			call.Usage = tc.first
			f := newFixture(t, scripted(call, reply("Done.", soma.StopEnd, tc.second)))
			cfg := f.config()
			cfg.Activity = true
			rec := &recorder{}
			ctx, _ := deadlineCtx(t, 5*time.Second)
			res, err := runAgent(ctx, cfg, "inspect", rec.observe, (&handler{}).call)
			if err != nil {
				t.Fatal(err)
			}
			if res.Outcome != OutcomeCompleted || res.Usage == nil || res.UsagePartial != tc.partial {
				t.Fatalf("result = %+v, want completed with usage and partial=%t", res, tc.partial)
			}
			wantCost(t, "result", res.Usage.Cost, tc.want)
			totals := map[int]*Usage{}
			for _, ev := range rec.all() {
				if ev.Kind == EventActivity && ev.Activity.Operation == nil {
					totals[ev.Activity.Requests] = ev.Activity.Usage
				}
			}
			if (totals[1] != nil) != (tc.first != nil) || totals[2] == nil {
				t.Fatalf("activity totals = %+v, want each request's reported usage", totals)
			}
			if tc.first != nil {
				var first *float64
				if tc.first.Cost > 0 {
					first = &tc.first.Cost
				}
				wantCost(t, "first activity", totals[1].Cost, first)
			}
			wantCost(t, "last activity", totals[2].Cost, tc.want)
		})
	}
}

func wantCost(t *testing.T, where string, got, want *float64) {
	t.Helper()
	switch {
	case got == nil && want == nil:
	case got == nil || want == nil:
		t.Errorf("%s cost known = %t, want %t", where, got != nil, want != nil)
	case *got != *want:
		t.Errorf("%s cost = %v, want %v", where, *got, *want)
	}
}
