package rpc

import (
	"context"
	"encoding/json"
	"testing"
)

func TestDriverPreviewRoundTrip(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var frames []interface{}
	d := &driver{
		ctx:       ctx,
		cancel:    cancel,
		send:      func(f interface{}) bool { frames = append(frames, f); return true },
		pending:   make(map[int64]struct{}),
		questions: make(map[string]*question),
		previews:  make(map[string]*previewReq),
	}
	opCtx, opCancel := context.WithCancel(ctx)
	defer opCancel()
	d.active = &operation{id: "op1", kind: "prompt", ctx: opCtx, cancel: opCancel}

	type res struct {
		url string
		err error
	}
	done := make(chan res, 1)
	go func() {
		u, err := d.PreviewPort(opCtx, 3000, 8080, "open")
		done <- res{u, err}
	}()

	// Wait for the preview_request frame to be published.
	for {
		d.mu.Lock()
		n := len(d.previews)
		d.mu.Unlock()
		if n == 1 {
			break
		}
	}

	rawParams, _ := json.Marshal(map[string]any{
		"request_id": "p1",
		"url":        "http://localhost:8080",
	})
	if err := d.resolvePreview(request{ID: 2, Method: "preview_result", Params: rawParams}); err != nil {
		t.Fatalf("resolvePreview error: %+v", err)
	}

	got := <-done
	if got.err != nil || got.url != "http://localhost:8080" {
		t.Fatalf("PreviewPort = (%q, %v), want (http://localhost:8080, nil)", got.url, got.err)
	}

	// Stale preview_result returns stale_preview.
	if err := d.resolvePreview(request{ID: 3, Method: "preview_result", Params: rawParams}); err == nil || err.Code != "stale_preview" {
		t.Fatalf("expected stale_preview, got %+v", err)
	}
}

func TestDecodePreviewRequestNotification(t *testing.T) {
	line := []byte(`{"type":"preview_request","operation_id":"op1","request_id":"p1","action":"open","port":3000,"local_port":8080}`)
	n, ok := decodeNotification("preview_request", line)
	if !ok || n.PreviewRequest == nil {
		t.Fatalf("decodeNotification failed: ok=%v n=%+v", ok, n)
	}
	if n.PreviewRequest.RequestID != "p1" || n.PreviewRequest.Port != 3000 || n.PreviewRequest.LocalPort != 8080 || n.PreviewRequest.Action != "open" {
		t.Fatalf("unexpected payload: %+v", n.PreviewRequest)
	}
}
