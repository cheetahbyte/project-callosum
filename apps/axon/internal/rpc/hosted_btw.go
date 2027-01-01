package rpc

import (
	"context"
	"strconv"
	"strings"
)

// hostedAside keeps the existing aside wire protocol, but routes results and
// cancellation exclusively to the originating attachment.
func (d *driver) hostedAside(r request) (interface{}, *protocolError) {
	owner := d.current
	if r.Method == "aside_cancel" {
		var p struct {
			AsideID *string `json:"aside_id"`
		}
		if err := params(r.Params, &p); err != nil {
			return nil, err
		}
		if p.AsideID == nil {
			return nil, invalidParams("An aside_id is required.")
		}
		if !strings.HasPrefix(*p.AsideID, owner.id+"/") {
			return struct{}{}, nil
		}
		return d.cancelAside(r.Params)
	}

	var p struct {
		Question string `json:"question"`
	}
	if err := params(r.Params, &p); err != nil {
		return nil, err
	}
	question := strings.TrimSpace(p.Question)
	if len(p.Question) > maxText || question == "" {
		return nil, invalidParams("A side question must be nonblank and may not exceed 1 MiB.")
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	if d.aside != nil {
		// A connection can vanish without sending aside_cancel. It must not
		// prevent the remaining attachments from asking a question.
		clientID, _, _ := strings.Cut(d.aside.id, "/")
		if d.clients[clientID] != nil {
			return nil, problem("busy", "A side question is already waiting for its answer.")
		}
		d.aside.cancel()
		d.aside = nil
	}
	d.nextAside++
	id := owner.id + "/a" + strconv.FormatUint(d.nextAside, 10)
	if !d.replyLocked(r.ID, struct {
		AsideID string `json:"aside_id"`
	}{id}, nil) {
		return nil, nil
	}
	ctx, cancel := context.WithCancel(d.ctx)
	call := &asideCall{id: id, cancel: cancel}
	d.aside = call
	d.asides.Add(1)
	go func() {
		defer d.asides.Done()
		defer cancel()
		answer, u, err := d.sess.aside(ctx, question)
		note := asideFinished{Type: "aside_finished", AsideID: id, Usage: wireUsage(u)}
		switch {
		case ctx.Err() != nil:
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
		d.sendToLocked(owner, note)
	}()
	return nil, nil // already acknowledged, including if publication failed
}
