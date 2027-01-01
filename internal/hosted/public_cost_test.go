//go:build darwin || linux

package hosted_test

import (
	"encoding/json"
	"strings"
	"testing"

	callosum "github.com/cheetahbyte/project-callosum/client"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestPublicClientDistinguishesKnownFromUnavailableCost(t *testing.T) {
	for _, tc := range []struct {
		name, usage, field string
		want               float64
	}{
		{"known", `{"input":7,"output":5,"cost":0.25}`, `"cost":0.25`, 0.25},
		{"zero", `{"input":7,"output":5,"cost":0}`, "", 0},
		{"absent", `{"input":7,"output":5}`, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := testCtx(t)
			e := newPublicEnv(t, func(_ int, s *somaSession) {
				s.start()
				s.raw(`{"done":true,"message":{"role":"assistant","blocks":[{"type":"text","text":"ok"}],"stopReason":"stop","usage":` + tc.usage + `}}`)
			})
			e.serve(e.runtime(runtime.Seams{}))
			c := e.open(ctx, callosum.Options{})
			started := publicStart(ctx, t, c, callosum.StartRequest{RequestID: callosum.NewRequestID(), Prompt: "go"})
			var s screen
			if err := s.follow(ctx, c, started.Run.RunID, callosum.Latest(), nil); err != nil {
				t.Fatal(err)
			}
			wantScreen(t, &s, started.Run.RunID, "ok", "completed")
			if s.view.Result == nil || s.view.Result.Usage == nil {
				t.Fatalf("result = %s, want usage", dump(s.view.Result))
			}
			u := s.view.Result.Usage
			if u.Input != 7 || u.Output != 5 || (u.Cost != nil) != (tc.field != "") || u.Cost != nil && *u.Cost != tc.want {
				t.Errorf("usage = %s, want the tokens and %q", dump(u), tc.field)
			}
			data, err := json.Marshal(u)
			if err != nil {
				t.Fatal(err)
			}
			if tc.field == "" && strings.Contains(string(data), "cost") || !strings.Contains(string(data), tc.field) {
				t.Errorf("JSON = %s, want field %q", data, tc.field)
			}
		})
	}
}
