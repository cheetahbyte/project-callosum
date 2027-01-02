package runtime_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestModelCatalogWithoutTarget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer secret-token" || r.Header.Get("Soma-Protocol") != "2" {
			t.Error("bad discovery request")
		}
		w.Header().Set("Soma-Protocol", "2")
		switch r.URL.RequestURI() {
		case "/v1/upstreams":
			_, _ = fmt.Fprint(w, `{"upstreams":["a+b","b","c"]}`)
		case "/v1/info?upstream=a%2Bb":
			_, _ = fmt.Fprint(w, `{"models":[{"id":"one","thinking":["high","low","future"],"effort":{"low":""}},{"id":"two","reasoning":false}]}`)
		case "/v1/info?upstream=b":
			http.Error(w, "private details", http.StatusServiceUnavailable)
		case "/v1/info?upstream=c":
			_, _ = fmt.Fprint(w, `{"models":[{"id":"one"}]}`)
		case "/v1/preferences":
			w.WriteHeader(http.StatusNotFound)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	}))
	defer srv.Close()
	h := newSettingsHost(t, nil, map[string]string{"SOMA_URL": srv.URL, "SOMA_UPSTREAM": ""})
	got := h.rt.ModelCatalog(t.Context())
	want := []runtime.CatalogModel{{Upstream: "a+b", ID: "one", Efforts: []string{"high"}}, {Upstream: "a+b", ID: "two", Efforts: []string{"off"}}, {Upstream: "c", ID: "one", Efforts: runtime.Efforts()}}
	if got.Version != 1 || got.Error != "" || !reflect.DeepEqual(got.Models, want) || len(got.Failures) != 1 || got.Failures[0].Upstream != "b" {
		t.Fatalf("catalog: %+v", got)
	}
	data, _ := json.Marshal(got)
	for _, s := range []string{"private", "secret-token", srv.URL} {
		if strings.Contains(string(data), s) {
			t.Error("leaked configuration or diagnostics")
		}
	}
	if _, err := os.Stat(h.dataDir); !os.IsNotExist(err) {
		t.Error("discovery opened history")
	}
}
