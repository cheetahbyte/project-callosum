package rpc

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

func hostedBtwDispatch(t *testing.T, run func(context.Context, string) (string, core.Usage, error)) (ask func(string, string, string) any, owner, peer <-chan any) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	d := &driver{ctx: ctx, multi: true, clients: make(map[string]*clientConn), sess: &sessionRuntime{aside: run}}
	t.Cleanup(func() {
		cancel()
		d.asides.Wait()
	})
	connect := func(id string) <-chan any {
		out := make(chan any, 8)
		d.clients[id] = &clientConn{id: id, send: func(frame any) bool { out <- frame; return true }}
		return out
	}
	out := map[string]<-chan any{"c1": connect("c1"), "c2": connect("c2")}
	return func(client, method, params string) any {
		t.Helper()
		d.current = d.clients[client]
		defer func() { d.current = nil }()
		shutdown, err := d.dispatch(inputFrame{request: request{ID: 1, Method: method, Params: json.RawMessage(params)}})
		if shutdown || err != nil {
			t.Fatalf("dispatch %s: shutdown=%v err=%v", method, shutdown, err)
		}
		return awaitDriver(t, out[client])
	}, out["c1"], out["c2"]
}

func hostedBtwID(t *testing.T, frame any) string {
	t.Helper()
	reply, ok := frame.(response)
	if !ok || reply.Error != nil {
		t.Fatalf("aside reply = %+v", frame)
	}
	raw, err := json.Marshal(reply.Result)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		AsideID string `json:"aside_id"`
	}
	if err := json.Unmarshal(raw, &result); err != nil || result.AsideID == "" {
		t.Fatalf("aside acknowledgement = %s (%v)", raw, err)
	}
	return result.AsideID
}

func TestHostedBtwReturnsTheAnswerOnlyToItsRequester(t *testing.T) {
	dispatch, owner, _ := hostedBtwDispatch(t, func(_ context.Context, question string) (string, core.Usage, error) {
		return "answer to " + question, core.Usage{Input: 2}, nil
	})
	id := hostedBtwID(t, dispatch("c1", "aside", `{"question":"  private question  "}`))
	frame := awaitDriver(t, owner)
	note, ok := frame.(asideFinished)
	if !ok || note.AsideID != id || note.Answer != "answer to private question" || note.Usage.Input != 2 || note.Error != nil {
		t.Fatalf("aside_finished = %+v", frame)
	}
	// A reply made under the publication lock must follow any notification
	// addressed to the peer. The peer should receive only its own reply.
	frame = dispatch("c2", "aside_cancel", `{"aside_id":"stale"}`)
	if reply, ok := frame.(response); !ok || reply.Error != nil {
		t.Fatalf("peer received unexpected frame: %+v", frame)
	}
}

func TestHostedBtwOnlyLetsItsRequesterCancel(t *testing.T) {
	started := make(chan context.Context, 1)
	dispatch, owner, _ := hostedBtwDispatch(t, func(ctx context.Context, _ string) (string, core.Usage, error) {
		started <- ctx
		<-ctx.Done()
		return "", core.Usage{}, ctx.Err()
	})
	id := hostedBtwID(t, dispatch("c1", "aside", `{"question":"waiting"}`))
	ctx := awaitDriver(t, started)
	params, err := json.Marshal(map[string]string{"aside_id": id})
	if err != nil {
		t.Fatal(err)
	}
	dispatch("c2", "aside_cancel", string(params))
	if ctx.Err() != nil {
		t.Fatal("a peer cancelled the requester's question")
	}
	// The notification can race the cancellation reply; both go only to c1.
	frame := dispatch("c1", "aside_cancel", string(params))
	if _, ok := frame.(response); ok {
		frame = awaitDriver(t, owner)
	}
	note, ok := frame.(asideFinished)
	if !ok || note.AsideID != id || note.Error == nil || note.Error.Code != "cancelled" {
		t.Fatalf("cancelled aside_finished = %+v", frame)
	}
}
