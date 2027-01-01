package config

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestExplicitSomaIsolation(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	home := t.TempDir()
	t.Setenv("AXON_HOME", home)
	// A global Load must fail, even if it would otherwise leave home untouched.
	if err := os.WriteFile(filepath.Join(home, "settings.json"), []byte("!"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"first", "second"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer "+name {
					t.Error("wrong bearer")
					w.WriteHeader(401)
					return
				}
				w.Header().Set(wire.HeaderProtocol, strconv.Itoa(wire.Version))
				switch r.URL.Path {
				case "/v1/upstreams":
					_ = json.NewEncoder(w).Encode(wire.Upstreams{Upstreams: []string{"local"}})
				case "/v1/info":
					_ = json.NewEncoder(w).Encode(wire.Info{Models: []ModelInfo{{ID: "allowed", ContextWindow: 16000, Input: []string{"image"}, Thinking: []string{"low"}}, {ID: "hidden"}}})
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			cfg, err := ExplicitSoma(t.Context(), root, srv.URL, name, []string{"local/allowed"}, "local/allowed", "low")
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Root != root || !slices.Equal(cfg.ModelRefs(), []string{"local/allowed"}) {
				t.Fatal("wrong root or offer")
			}
			if _, _, err := cfg.Model("local/hidden"); err == nil {
				t.Fatal("unoffered model resolved")
			}
			_, info, err := cfg.Model("local/allowed")
			if err != nil || info.ContextWindow != 16000 || !slices.Contains(info.Input, "image") || !slices.Equal(info.Levels(), []string{"low"}) {
				t.Fatal("lost capabilities")
			}
			if _, err := ExplicitSoma(t.Context(), root, srv.URL, name, []string{"local/allowed"}, "local/allowed", "high"); err == nil {
				t.Fatal("unsupported default thinking accepted")
			}
		})
	}
}
