//go:build darwin || linux

package hosted_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/desktop"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	hostwire "github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestScreenshotsAreReadOnlyThroughTheAssistantAndRunThatTookThem(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		switch n {
		case 0:
			s.toolCall("w", "start_work", `{"project":"garden","instructions":"test the app"}`)
		case 1:
			s.answer("Started.")
		default:
			s.answer("Done.")
		}
	})
	h := e.servePersonal()
	project, err := h.rt.CreateProject(ctx, "garden")
	if err != nil {
		t.Fatal(err)
	}
	ada, bob := addHostedAgent(ctx, t, h.rt, project.ID, "ada"), addHostedAgent(ctx, t, h.rt, project.ID, "bob")
	device := e.pairDevice(ctx, "mac")
	mac := remoteClient(t, h.base, device)
	source := say(ctx, t, mac, ada.ID, "one", "Test the app")
	endHostedTurn(ctx, t, mac, source.RunID, "Started.")
	for range 4 {
		receive(ctx, t, e.f.dispatched) // the report starts after the assignment ends
	}
	work := readChat(ctx, t, mac, ada.ID).Turns[0].ProjectWork
	if len(work) != 1 || work[0].Outcome != "completed" {
		t.Fatalf("project work = %s", dump(work))
	}
	// The work's conversation goes on in its checkout; its clients see that turn too.
	served := e.workspace
	e.workspace = work[0].Workspace
	if _, err = e.runtime(runtime.Seams{}).Run(ctx, runtime.Request{Prompt: "Check again", Conversation: work[0].ConversationID}, func(runtime.Event) {}); err != nil {
		t.Fatal(err)
	}
	e.workspace = served
	continued, err := mac.AssistantProjectTurns(ctx, ada.ID, work[0].RunID)
	if err != nil || len(continued.Turns) != 2 {
		t.Fatalf("continued work = %s, %v", dump(continued), err)
	}
	next := continued.Turns[1].RunID
	other := say(ctx, t, mac, bob.ID, "two", "Hello")
	endHostedTurn(ctx, t, mac, other.RunID, "Done.")

	shots := map[string][]byte{}
	for i, run := range []string{source.RunID, work[0].RunID, next, other.RunID} {
		shots[run] = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{byte(i + 1)}, 200<<10)...)
		if err = desktop.SaveEvidence(e.dataDir, run, "op-"+run, shots[run]); err != nil {
			t.Fatal(err)
		}
	}

	check := func(when string, c *client.Client) {
		t.Helper()
		for _, run := range []string{source.RunID, work[0].RunID, next} {
			view, readErr := c.AssistantScreenshots(ctx, ada.ID, run)
			if readErr != nil || view.RunID != run || len(view.Screenshots) != 1 || view.Screenshots[0].OperationID != "op-"+run || view.Screenshots[0].Size != int64(len(shots[run])) {
				t.Fatalf("%s: screenshots of %s = %s, %v", when, run, dump(view), readErr)
			}
			data, readErr := c.AssistantScreenshot(ctx, ada.ID, run, "op-"+run)
			if readErr != nil || !bytes.Equal(data, shots[run]) {
				t.Errorf("%s: screenshot of %s = %d bytes, %v", when, run, len(data), readErr)
			}
		}
		for what, target := range map[string][2]string{
			"another assistant's run":             {ada.ID, other.RunID},
			"another assistant's work":            {bob.ID, work[0].RunID},
			"another assistant's later work turn": {bob.ID, next},
			"a run ID prefix":                     {ada.ID, source.RunID[:8]},
			"an unsafe run":                       {ada.ID, "../" + source.RunID},
		} {
			_, readErr := c.AssistantScreenshots(ctx, target[0], target[1])
			wantCode(t, when+": list "+what, readErr, hostwire.CodeUnknownRun)
			_, readErr = c.AssistantScreenshot(ctx, target[0], target[1], "op-"+other.RunID)
			wantCode(t, when+": read "+what, readErr, hostwire.CodeUnknownRun)
		}
		_, readErr := c.AssistantScreenshot(ctx, ada.ID, source.RunID, "op-"+work[0].RunID)
		wantCode(t, when+": another run's screenshot", readErr, hostwire.CodeUnknownScreenshot)
		_, readErr = c.AssistantScreenshots(ctx, strings.Repeat("0", 32), source.RunID)
		wantCode(t, when+": unknown assistant", readErr, hostwire.CodeUnknownAssistant)
	}
	check("paired", mac)
	check("socket", client.New(e.path))
	if err = h.stop(); err != nil {
		t.Fatal(err)
	}
	h = e.servePersonal()
	reopened := remoteClient(t, h.base, device)
	check("after restart", reopened)

	if err = client.New(e.path).RevokeClient(ctx, "mac"); err != nil {
		t.Fatal(err)
	}
	if data, readErr := reopened.AssistantScreenshot(ctx, ada.ID, source.RunID, "op-"+source.RunID); readErr == nil || data != nil {
		t.Errorf("revoked client read %d bytes, %v", len(data), readErr)
	}
}
