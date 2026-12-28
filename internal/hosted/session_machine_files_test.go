//go:build darwin || linux

package hosted_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestPairedClientReceivesFilesFromExactComputer(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		if n%2 == 0 {
			s.toolCall("attach", "attach_file", `{"path":"proof.txt"}`)
			return
		}
		s.answer("Done.")
	})
	hub := serveSessionHub(t, e)
	target, other := hub.connect(ctx, "same name"), hub.connect(ctx, "same name")
	for dir, content := range map[string]string{target.dir: "target", other.dir: "other", e.workspace: "runtime"} {
		if err := os.WriteFile(filepath.Join(dir, "proof.txt"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h := serveRemote(t, hosted.Options{Runtime: e.runtime(runtime.Seams{})}, hosted.RemoteOptions{})
	paired, enrollment := h.pair("desktop")

	start := wire.StartRequest{RequestID: "first", Prompt: "return it", Workspace: e.workspace, Machine: target.id + "/docs"}
	first, err := paired.Start(ctx, start)
	if err != nil {
		t.Fatal(err)
	}
	collectAll(ctx, t, paired, first.Run.RunID, client.After(0))

	reconnected := remoteClient(t, h.base, enrollment)
	second, err := reconnected.Start(ctx, wire.StartRequest{RequestID: "second", Prompt: "again", ConversationID: first.Run.ConversationID, ExpectedRunID: first.Run.RunID})
	if err != nil {
		t.Fatal(err)
	}
	collectAll(ctx, t, reconnected, second.Run.RunID, client.After(0))

	target.stop()
	hub.await(ctx, target.id, false)
	again, err := reconnected.Start(ctx, start)
	if err != nil || !again.Duplicate || again.Run.RunID != first.Run.RunID {
		t.Errorf("resend while offline = %+v, %v; want the first run", again, err)
	}
	for _, run := range []string{first.Run.RunID, second.Run.RunID} {
		got, readErr := reconnected.ReplyFile(ctx, first.Run.ConversationID, run, 0)
		if readErr != nil || string(got) != "target" {
			t.Errorf("reply file of %s = %q, %v; want the target Computer's", run, got, readErr)
		}
	}
	e.wantModelRequests(4)
}
