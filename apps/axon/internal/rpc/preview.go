package rpc

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

type previewReq struct {
	id          string
	operationID string
	ctx         context.Context
	result      chan previewReply
}

type previewReply struct {
	url string
	err error
}

type previewRequestFrame struct {
	Type        string `json:"type"`
	OperationID string `json:"operation_id"`
	RequestID   string `json:"request_id"`
	Action      string `json:"action"`
	Port        int    `json:"port"`
	LocalPort   int    `json:"local_port,omitempty"`
}

func (d *driver) PreviewPort(ctx context.Context, port, localPort int, action string) (string, error) {
	d.mu.Lock()
	if err := ctx.Err(); err != nil {
		d.mu.Unlock()
		return "", err
	}
	if d.active == nil {
		d.mu.Unlock()
		return "", errors.New("no active operation for the preview request")
	}
	d.nextP++
	pr := &previewReq{
		id:          fmt.Sprintf("p%d", d.nextP),
		operationID: d.active.id,
		ctx:         ctx,
		result:      make(chan previewReply, 1),
	}
	if !d.publish(previewRequestFrame{"preview_request", pr.operationID, pr.id, action, port, localPort}) {
		d.mu.Unlock()
		return "", d.ctx.Err()
	}
	d.previews[pr.id] = pr
	opCtx := d.active.ctx
	d.mu.Unlock()

	select {
	case rep := <-pr.result:
		return rep.url, rep.err
	case <-ctx.Done():
		d.cancelPreview(pr, ctx.Err())
	case <-opCtx.Done():
		d.cancelPreview(pr, opCtx.Err())
	}
	rep := <-pr.result
	return rep.url, rep.err
}

func (d *driver) cancelPreview(pr *previewReq, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.previews[pr.id] != nil {
		delete(d.previews, pr.id)
		pr.result <- previewReply{err: err}
	}
}

func (d *driver) resolvePreview(r request) *protocolError {
	var p struct {
		RequestID string `json:"request_id"`
		URL       string `json:"url,omitempty"`
		Error     string `json:"error,omitempty"`
	}
	if err := params(r.Params, &p); err != nil {
		return err
	}
	if p.RequestID == "" {
		return invalidParams("A request_id is required.")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	pr := d.previews[p.RequestID]
	if pr == nil || pr.ctx.Err() != nil || d.active == nil || d.active.ctx.Err() != nil {
		return problem("stale_preview", "The preview request is no longer open.")
	}
	var rep previewReply
	if msg := strings.TrimSpace(p.Error); msg != "" {
		rep.err = errors.New(msg)
	} else {
		rep.url = p.URL
	}
	if d.replyLocked(r.ID, struct{}{}, nil) {
		delete(d.previews, p.RequestID)
		pr.result <- rep
	}
	return nil
}
