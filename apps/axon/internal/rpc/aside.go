package rpc

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
)

// asideCall is the side question waiting for its answer.
type asideCall struct {
	id     string
	cancel context.CancelFunc
}

// asideFinished is the notification that ends an accepted side question.
type asideFinished struct {
	Type    string         `json:"type"`
	AsideID string         `json:"aside_id"`
	Answer  string         `json:"answer"`
	Usage   usage          `json:"usage"`
	Error   *protocolError `json:"error"`
}

// ask answers a side question off the dispatcher. It is not an operation:
// it neither waits for nor disturbs the active one and emits no events. The
// request is answered at once with the question's aside_id, so a proxy that
// serializes requests is never blocked, and the answer follows as an
// aside_finished notification.
func (d *driver) ask(r request) *protocolError {
	var p struct {
		Question string `json:"question"`
	}
	if err := params(r.Params, &p); err != nil {
		return err
	}
	question := strings.TrimSpace(p.Question)
	if len(p.Question) > maxText || question == "" {
		return invalidParams("A side question must be nonblank and may not exceed 1 MiB.")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.aside != nil {
		return problem("busy", "A side question is already waiting for its answer.")
	}
	d.nextAside++
	ctx, cancel := context.WithCancel(d.ctx)
	call := &asideCall{id: "a" + strconv.FormatUint(d.nextAside, 10), cancel: cancel}
	d.aside = call
	// The reply is published under d.mu before the goroutine can take it, so
	// it always precedes the call's notification on the wire.
	d.replyLocked(r.ID, struct {
		AsideID string `json:"aside_id"`
	}{call.id}, nil)
	d.asides.Add(1)
	go func() {
		defer d.asides.Done()
		defer cancel()
		answer, u, err := d.sess.aside(ctx, question)
		note := asideFinished{Type: "aside_finished", AsideID: call.id, Usage: wireUsage(u)}
		switch {
		case err != nil && ctx.Err() != nil:
			note.Error = problem("cancelled", "The side question was cancelled.")
		case err != nil:
			note.Error = problem("operation_failed", err.Error())
		default:
			note.Answer = answer
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.aside == call {
			d.aside = nil
		}
		d.publish(note)
	}()
	return nil
}

// cancelAside cancels the side question aside_id names and frees its slot at
// once; any other id is a no-op. The cancelled question still ends with its
// own aside_finished notification.
func (d *driver) cancelAside(raw json.RawMessage) (interface{}, *protocolError) {
	var p struct {
		AsideID *string `json:"aside_id"`
	}
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	if p.AsideID == nil {
		return nil, invalidParams("An aside_id is required.")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.aside != nil && d.aside.id == *p.AsideID {
		d.aside.cancel()
		d.aside = nil
	}
	return struct{}{}, nil
}
