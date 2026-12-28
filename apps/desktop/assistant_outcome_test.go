package main

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestAssistantFixesABlockerWithoutAnotherMessage(t *testing.T) {
	f := newFixture(t)
	assistant := f.assistant()
	rt := f.back.runtime(f.project)
	project, err := rt.CreateProject(t.Context(), "garden")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = rt.AddProjectAgent(t.Context(), project.ID, assistant); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	f.mu.Lock()
	f.script = func(request wire.StreamRequest) string {
		step := calls.Add(1)
		switch step {
		case 1:
			return `{"role":"assistant","blocks":[{"type":"tool_call","callId":"w","name":"start_work","args":{"project":"garden","instructions":"Verify the release"}}],"stopReason":"tool_calls"}`
		case 4:
			return `{"role":"assistant","blocks":[{"type":"tool_call","callId":"fix","name":"continue_work","args":{"next_step":"Repair the build and retest."}}],"stopReason":"tool_calls"}`
		case 6:
			msgs := request.Request.Messages
			if !strings.Contains(msgs[len(msgs)-1].Text(), "Repair the build") {
				t.Error("continuation did not reach the worker")
			}
		}
		text := map[int32]string{2: "Verification requested.", 3: "Blocked by build failure.", 5: "The build failed. I requested a fix.", 6: "Retest passed.", 7: "Release verified."}[step]
		return fmt.Sprintf(`{"role":"assistant","blocks":[{"type":"text","text":%q}],"stopReason":"stop"}`, text)
	}
	f.mu.Unlock()
	w := f.open()
	w.shows("callo")
	w.click("callo")
	w.send("Verify the release")
	w.until("assistant reports verified result", func() bool {
		w.Advance(assistantPoll)
		return w.HasText("Release verified.")
	})
	again := f.open()
	again.shows("callo")
	again.click("callo")
	again.shows("Release verified.")
	again.shows("The build failed. I requested a fix.")
	if calls.Load() != 7 {
		t.Fatalf("got %d requests", calls.Load())
	}
}
