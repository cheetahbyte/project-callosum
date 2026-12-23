package inference

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDiscoverModelPages(t *testing.T) {
	const count = discoveryPageSize + 1
	ids := make([]map[string]string, 0, count)
	for i := range count {
		ids = append(ids, map[string]string{"id": fmt.Sprintf("model-%d", i)})
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Soma-Protocol", "2")
		switch r.URL.RequestURI() {
		case "/v1/upstreams":
			_, _ = io.WriteString(w, `{"upstreams":["test"]}`)
		case "/v1/info?upstream=test":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": ids})
		case "/v1/preferences":
			_, _ = io.WriteString(w, `{"upstream":"test","model":"model-0"}`)
		default:
			t.Errorf("unexpected catalog request: %s", r.URL)
		}
	}))
	defer srv.Close()
	cfg := Config{Endpoint: srv.URL, Token: "fixture-token"}
	first, err := discoverModelPage(t.Context(), cfg, 0)
	if err != nil || len(first.Models) != discoveryPageSize || first.NextOffset != discoveryPageSize {
		t.Fatalf("first page: %+v, %v", first, err)
	}
	second, err := discoverModelPage(t.Context(), cfg, first.NextOffset)
	if err != nil || len(second.Models) != 1 || second.Models[0].Model != ids[count-1]["id"] || second.NextOffset != 0 {
		t.Fatalf("last page: %+v, %v", second, err)
	}
	if second.AccountDefault == nil || second.AccountDefault.Model != "model-0" || second.AccountDefault.Effort != "" {
		t.Fatalf("expected the known account model without an assumed effort, got %+v", second.AccountDefault)
	}
}
