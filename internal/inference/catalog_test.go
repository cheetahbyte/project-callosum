package inference

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDiscoverRefusesInvalidUpstreamLists(t *testing.T) {
	for _, body := range []string{`null`, `{}`, `{"upstreams":[" "]}`, `{"upstreams":["secret-token"]}`, `{"upstreams":[]}` + strings.Repeat(" ", maxCatalogBytes)} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Soma-Protocol", "2")
			_, _ = io.WriteString(w, body)
		}))
		groups, msg := Discover(t.Context(), Config{Endpoint: srv.URL, Token: "secret-token"})
		srv.Close()
		if len(groups) > 0 || msg == "" || strings.Contains(msg, "secret-token") {
			t.Errorf("invalid upstreams: %v, %q", groups, msg)
		}
	}
}

func TestDiscoveryCancellationStopsCatalogRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Soma-Protocol", "2")
		if r.URL.Path == "/v1/upstreams" {
			_, _ = io.WriteString(w, `{"upstreams":["single"]}`)
			return
		}
		cancel()
		<-r.Context().Done()
	}))
	defer srv.Close()
	groups, msg := Discover(ctx, Config{Endpoint: srv.URL, Token: "secret-token"})
	if msg != "" || len(groups) != 1 || !strings.Contains(groups[0].Message, "cancelled") {
		t.Fatalf("cancel: %v, %q", groups, msg)
	}
}
