package runtime_test

import (
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestConversationCacheSession(t *testing.T) {
	rt, workspace, data := host(t, runtime.Seams{})
	gateway := newScripted(t, func(_ int, _ wire.Request) string { return answer("ok") })
	turn := func(conv string) string {
		var seen events
		_, err := rt.Run(deadline(t), runtime.Request{Model: gateway.model(), Prompt: "hello", Conversation: conv}, seen.observe)
		if err != nil {
			t.Fatal(err)
		}
		return seen.accepted(t).ConversationID
	}
	id := turn("")
	rt = runtime.New(runtime.Options{DataDir: data, Workspace: workspace})
	turn(id)
	turn("")
	req := gateway.requests()
	if len(req) != 3 || req[0].SessionID == "" || req[0].SessionID != req[1].SessionID || req[0].SessionID == req[2].SessionID {
		t.Fatal("expected one stable Soma session per conversation across restart")
	}
}
