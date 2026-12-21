package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/terminal"
)

func TestPickerModelsStructuredDiscoveryAndPartialFailure(t *testing.T) {
	srv := pickerCatalogServer(t)
	defer srv.Close()
	tr := &inProcess{dataDir: t.TempDir(), env: func(k string) string {
		switch k {
		case "SOMA_URL":
			return srv.URL
		case "SOMA_TOKEN":
			return "secret-token"
		}
		return ""
	}}
	entries, err := tr.PickerModels(t.Context(), t.TempDir(), "", terminal.Choice{})
	if len(entries) != 1 || entries[0].Value != "good/vendor/model" || entries[0].Label != entries[0].Value || !strings.Contains(entries[0].Detail, "high") {
		t.Fatalf("entries: %+v", entries)
	}
	if err == nil || !strings.Contains(err.Error(), "bad") || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("partial error: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = tr.PickerModels(ctx, t.TempDir(), "", terminal.Choice{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}

}

func TestPickerConversationsWorkspaceAndExactID(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("answer") })
	tr, dir := transportFor(t, p)
	result, err := tr.Send(t.Context(), terminal.Turn{Prompt: "hello", Workspace: dir}, func(terminal.Event) {})
	if err != nil || result.Conversation == "" {
		t.Fatalf("send: %+v %v", result, err)
	}
	entries, err := tr.PickerConversations(t.Context(), dir)
	if err != nil || len(entries) != 1 || entries[0].Value != result.Conversation || entries[0].Label != result.Conversation || !strings.Contains(entries[0].Detail, "completed") {
		t.Fatalf("entries: %+v, %v", entries, err)
	}
	entries, err = tr.PickerConversations(t.Context(), t.TempDir())
	if err != nil || len(entries) != 0 {
		t.Fatalf("other workspace: %+v, %v", entries, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := tr.PickerConversations(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}

func pickerCatalogServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Soma-Protocol", "2")
		switch r.URL.Path {
		case "/v1/upstreams":
			_, _ = fmt.Fprint(w, `{"upstreams":["good","bad"]}`)
		case "/v1/info":
			if r.URL.Query().Get("upstream") == "bad" {
				http.Error(w, "private upstream details", http.StatusServiceUnavailable)
				return
			}
			_, _ = fmt.Fprint(w, `{"models":[{"id":"vendor/model","thinking":["low","high"]}]}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	}))
}
