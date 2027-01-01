package runtime_test

import (
	"os"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestConversationContinuesAfterEmptyReplies(t *testing.T) {
	const empty = `{"role":"assistant","blocks":[],"stopReason":"stop"}`
	for name, retain := range map[string]bool{"summarized": false, "retained": true} {
		t.Run(name, func(t *testing.T) {
			rt, workspace, dataDir := host(t, runtime.Seams{})
			gateway := newScripted(t, func(n int, _ wire.Request) string {
				switch n {
				case 0:
					return calls(callBlock("c1", "shell", `{"command":"printf x >> effects.txt"}`))
				case 1, 2:
					return empty
				}
				return answer("still here")
			})
			var seen events
			req := runtime.Request{Prompt: "first", Model: gateway.model(), Retain: retain}
			res, err := rt.Run(deadline(t), req, seen.observe)
			if err != nil || res.Outcome != inference.OutcomeCompleted || len(gateway.requests()) != 3 {
				t.Fatalf("first turn = %+v, err = %v, requests = %d", res, err, len(gateway.requests()))
			}

			reopened := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
			req.Prompt, req.Conversation = "second", seen.accepted(t).ConversationID
			res, err = reopened.Run(deadline(t), req, nil)
			if err != nil || res.Text != "still here" {
				t.Fatalf("second turn = %+v, err = %v", res, err)
			}
			root, err := os.OpenRoot(workspace)
			if err != nil {
				t.Fatal(err)
			}
			data, err := root.ReadFile("effects.txt")
			if closeErr := root.Close(); closeErr != nil {
				t.Fatal(closeErr)
			}
			if err != nil || string(data) != "x" {
				t.Fatalf("effects = %q, err = %v; the command must run once", data, err)
			}
		})
	}
}
