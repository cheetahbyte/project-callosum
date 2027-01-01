package main

import (
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/rpc"
	"github.com/cheetahbyte/axon/internal/tui"
)

func TestHostedBtwShowsTheRPCAnswerWithoutChangingTheEditor(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() { _ = server.Close(); _ = client.Close() })
	if err := server.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	a := &attachUI{screen: tui.NewScreen(nil), width: 80, editor: tui.NewEditor(nil), running: true,
		client: axonSession{Client: rpc.NewClient(client, client)}, rpcResults: make(chan attachRPCResult, 1)}
	t.Cleanup(a.closeHostedBtw)
	a.editor.SetText("draft prompt")
	before := a.screen.NextSeq()
	a.hostedBtw("  how does this work?  ")

	var req struct {
		ID     int
		Method string
		Params struct{ Question string }
	}
	if err := json.NewDecoder(server).Decode(&req); err != nil || req.Method != "aside" || req.Params.Question != "how does this work?" {
		t.Fatalf("aside request = %+v (%v)", req, err)
	}
	enc := json.NewEncoder(server)
	if err := enc.Encode(map[string]any{"id": req.ID, "result": map[string]string{"aside_id": "c1/a1"}}); err != nil {
		t.Fatal(err)
	}
	if err := enc.Encode(map[string]string{"type": "aside_finished", "aside_id": "c1/a1", "answer": "From the **snapshot**."}); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-a.rpcResults:
		r.fn()
	case <-time.After(3 * time.Second):
		t.Fatal("aside answer did not arrive")
	}
	view := a.hostedBtwPanel()
	panel := strings.Join(plain(view.RenderMenu(60, 10)), "\n")
	if !strings.Contains(panel, "From the snapshot.") || strings.Contains(panel, "Waiting") {
		t.Fatalf("answered panel = %q", panel)
	}
	if a.editor.Text() != "draft prompt" || !a.running || a.screen.NextSeq() != before {
		t.Fatal("aside disturbed the editor, active run, or transcript")
	}
}
