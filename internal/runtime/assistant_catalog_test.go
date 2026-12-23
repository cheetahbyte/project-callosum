package runtime_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestAssistantDiscoversSelectableModels(t *testing.T) {
	rt, _, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	gateway := newCatalogGateway(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("catalog", "discover_models", `{}`))
		}
		return answer("Here are the model choices")
	}, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case "/v1/upstreams":
			_, _ = fmt.Fprint(w, `{"upstreams":["test+upstream"]}`)
		case "/v1/info?upstream=test%2Bupstream":
			_, _ = fmt.Fprint(w, `{"models":[{"id":"family/model-v2","thinking":["high","low","future"],"effort":{"low":""}}],"apiKey":"private-provider-key"}`)
		case "/v1/preferences":
			_, _ = fmt.Fprint(w, `{"upstream":"test+upstream","model":"family/model-v2","reasoningEffort":"high"}`)
		default:
			t.Errorf("unexpected catalog request: %s", r.URL)
		}
	})
	main := runtime.New(runtime.Options{DataDir: data})
	if _, err := main.AssistantChat(deadline(t), a.ID, "Which models can I use?", runtime.AgentRunOptions{Model: gateway.model()}); err != nil {
		t.Fatal(err)
	}
	reqs := gateway.requests()
	if len(reqs) != 2 || !slices.Contains(delegToolNames(reqs[0]), "discover_models") {
		t.Fatalf("expected discovery in main chat and two model requests; got %d requests", len(reqs))
	}
	result := delegToolResult(t, reqs[1], "catalog")
	var got struct {
		Models []struct {
			Upstream string
			Model    string
			Efforts  []string
		}
		AccountDefault struct{ Upstream, Model, Effort string } `json:"account_default"`
	}
	if err := json.Unmarshal([]byte(result.Text()), &got); result.IsError || err != nil {
		t.Fatalf("discovery result: %s (%v)", result.Text(), err)
	}
	if len(got.Models) != 1 || got.Models[0].Upstream != "test+upstream" || got.Models[0].Model != "family/model-v2" || !slices.Equal(got.Models[0].Efforts, []string{"high"}) {
		t.Fatalf("unexpected models: %+v", got.Models)
	}
	if got.AccountDefault.Upstream != "test+upstream" || got.AccountDefault.Model != "family/model-v2" || got.AccountDefault.Effort != "high" {
		t.Fatalf("unexpected default: %+v", got.AccountDefault)
	}
	for _, secret := range []string{"fixture-token", "private-provider-key", gateway.srv.URL} {
		if strings.Contains(result.Text(), secret) {
			t.Fatal("catalog exposed private data")
		}
	}
}

func newCatalogGateway(t *testing.T, step func(int, wire.Request) string, get http.HandlerFunc) *scripted {
	t.Helper()
	return newScriptedWithCatalog(t, step, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer fixture-token" || r.Header.Get("Soma-Protocol") != "2" {
			t.Error("discovery did not use the turn's authenticated read-only catalog")
			http.Error(w, "private auth details", http.StatusForbidden)
			return
		}
		w.Header().Set("Soma-Protocol", "2")
		get(w, r)
	})
}

func TestAssistantModelDiscoveryCatalogStates(t *testing.T) {
	for _, tc := range []struct {
		name        string
		upstreams   string
		status      int
		infoStatus  int
		info        string
		want        string
		preferences bool
	}{
		{name: "no upstreams", upstreams: `{"upstreams":[]}`, want: `{"models":[]}`},
		{name: "no models", upstreams: `{"upstreams":["test"]}`, info: `{"models":[]}`, want: `{"models":[]}`},
		{name: "missing model list", upstreams: `{"upstreams":["test"]}`, info: `{}`, want: "model catalog incomplete"},
		{name: "unavailable", status: http.StatusServiceUnavailable, want: "model catalog unavailable"},
		{name: "denied", status: http.StatusForbidden, want: "Soma rejected the credential"},
		{name: "all upstreams unavailable", upstreams: `{"upstreams":["test"]}`, infoStatus: http.StatusForbidden, want: "model catalog incomplete"},
		{name: "partial", upstreams: `{"upstreams":["test","restricted-provider"]}`, info: `{"models":[{"id":"allowed","reasoning":false}]}`,
			want: `{"models":[{"upstream":"test","model":"allowed","efforts":["off"]}],"unavailable_upstreams":1}`, preferences: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, _, data := host(t, runtime.Seams{})
			a := createAssistant(t, rt, "ada")
			gateway := newCatalogGateway(t, func(n int, _ wire.Request) string {
				if n == 0 {
					return calls(callBlock("catalog", "discover_models", `{}`))
				}
				return answer("Noted")
			}, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.RequestURI() {
				case "/v1/upstreams":
					if tc.status != 0 {
						http.Error(w, "private upstream diagnostics", tc.status)
						return
					}
					_, _ = fmt.Fprint(w, tc.upstreams)
				case "/v1/info?upstream=test":
					if tc.infoStatus != 0 {
						http.Error(w, "private upstream diagnostics", tc.infoStatus)
						return
					}
					_, _ = fmt.Fprint(w, tc.info)
				case "/v1/info?upstream=restricted-provider":
					http.Error(w, "private upstream diagnostics", http.StatusForbidden)
				case "/v1/preferences":
					if !tc.preferences {
						t.Error("preferences queried without selectable models")
					}
					_, _ = fmt.Fprint(w, `{"upstream":"restricted-provider","model":"restricted-model","reasoningEffort":"high"}`)
				default:
					t.Errorf("unexpected catalog request: %s", r.URL)
				}
			})
			if _, err := runtime.New(runtime.Options{DataDir: data}).AssistantChat(deadline(t), a.ID, "List choices", runtime.AgentRunOptions{Model: gateway.model()}); err != nil {
				t.Fatal(err)
			}
			result := delegToolResult(t, gateway.requests()[1], "catalog")
			if strings.HasPrefix(tc.want, "{") {
				if result.IsError || result.Text() != tc.want {
					t.Fatalf("expected %s, got %s", tc.want, result.Text())
				}
			} else if !result.IsError || !strings.Contains(result.Text(), tc.want) {
				t.Fatalf("expected error containing %q, got %s", tc.want, result.Text())
			}
			for _, private := range []string{"private upstream diagnostics", "restricted-provider", "restricted-model"} {
				if strings.Contains(result.Text(), private) {
					t.Fatal("catalog exposed restricted data")
				}
			}
		})
	}
}

func TestDiscoveredPairCanStartWorkAndDelegate(t *testing.T) {
	s := setupTwoProjects(t)
	gateway := newCatalogGateway(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			return calls(callBlock("catalog", "discover_models", `{}`))
		case 1:
			var page struct {
				Models []struct {
					Upstream, Model string
					Efforts         []string
				}
			}
			if err := json.Unmarshal([]byte(lastText(req)), &page); err != nil || len(page.Models) != 1 || len(page.Models[0].Efforts) != 1 {
				t.Errorf("unexpected catalog: %s (%v)", lastText(req), err)
				return answer("No usable target")
			}
			m := page.Models[0]
			return calls(
				callBlock("work", "start_work", fmt.Sprintf(`{"project":"crumble","instructions":"Check the project","upstream":%q,"model":%q,"effort":%q}`, m.Upstream, m.Model, m.Efforts[0])),
				callBlock("child", "delegate", fmt.Sprintf(`{"brief":"Check as a delegate","upstream":%q,"model":%q,"effort":%q}`, m.Upstream, m.Model, m.Efforts[0])))
		default:
			if slices.Contains(toolNames(req), "discover_models") && req.Model == "family/selectable" {
				t.Error("discovery unexpectedly offered outside main chat")
			}
			return answer("Done")
		}
	}, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case "/v1/upstreams":
			_, _ = fmt.Fprint(w, `{"upstreams":["test"]}`)
		case "/v1/info?upstream=test":
			_, _ = fmt.Fprintf(w, `{"models":[{"id":"family/selectable","thinking":["low"]},{"id":%q}]}`, strings.Repeat("x", 257))
		case "/v1/preferences":
			http.Error(w, "no preferences", http.StatusNotFound)
		default:
			t.Errorf("unexpected catalog request: %s", r.URL)
		}
	})
	if _, err := s.chat.AssistantChat(deadline(t), s.assistant.ID, "Choose a target for both tasks", runtime.AgentRunOptions{Model: gateway.model()}); err != nil {
		t.Fatal(err)
	}
	var work, delegate bool
	upstreams := gateway.requestedUpstreams()
	for i, req := range gateway.requests() {
		if req.Model == "family/selectable" && upstreams[i] == "test" && req.Thinking == "low" {
			work = work || strings.Contains(req.System, "CRUMBLE-GUIDE")
			delegate = delegate || delegFrom(req, "Check as a delegate")
		}
	}
	if !work || !delegate {
		t.Fatalf("discovered target did not reach both request paths: start_work=%v delegate=%v", work, delegate)
	}
}
