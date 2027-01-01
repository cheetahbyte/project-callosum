package subagent

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/config"
)

func TestNewSubagentsRouteByCapabilityAndPrecedence(t *testing.T) {
	m := delegationManager(t, 1)
	models := []config.ModelInfo{{ID: "parent"}, {ID: "lead"}, {ID: "worker"}, {ID: "defined"}, {ID: "explicit"}}
	m.o.Config.Providers = map[string]config.ProviderConfig{
		"demo": {Name: "demo", API: "soma", APIKey: "test-key", BaseURL: "http://127.0.0.1:1", Models: models},
	}
	m.o.Config.Settings.DefaultLeadModel = "demo/lead"
	m.o.Config.Settings.DefaultWorkerModel = "demo/worker"
	m.o.ParentModel = func() (string, string) { return "demo/parent", "off" }

	for _, tc := range []struct {
		name, definition, call, want string
		delegate                     bool
	}{
		{name: "lead default", delegate: true, want: "lead"},
		{name: "root worker default", want: "worker"},
		{name: "definition beats lead default", delegate: true, definition: "demo/defined", want: "defined"},
		{name: "definition beats worker default", definition: "demo/defined", want: "defined"},
		{name: "call beats definition", delegate: true, definition: "demo/defined", call: "demo/explicit", want: "explicit"},
		{name: "unavailable definition falls through", definition: "demo/missing", want: "worker"},
		{name: "unavailable role default falls through", want: "parent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "unavailable role default falls through" {
				m.o.Config.Settings.DefaultWorkerModel = "demo/missing"
				defer func() { m.o.Config.Settings.DefaultWorkerModel = "demo/worker" }()
			}
			l, _, failure := m.resolve(Definition{Model: tc.definition}, tc.call, "", tc.delegate)
			if failure != "" {
				t.Fatal(failure)
			}
			if l.info.ID != tc.want || l.thinking != "off" {
				t.Fatalf("got model %q and thinking %q; want %q and off", l.info.ID, l.thinking, tc.want)
			}
		})
	}
	// The nested manager receives the same settings, but not lead capability.
	lead := delegationChild(t, m, m.o.Definitions[0], nil)
	l, _, failure := lead.delegates.resolve(Definition{}, "", "", false)
	if failure != "" || l.info.ID != "worker" {
		t.Fatalf("delegated worker: model %q, error %s", l.info.ID, failure)
	}
}

func TestNewSubagentResolvesBareModelFamilies(t *testing.T) {
	m := delegationManager(t, 1)
	provider := func(name string, ids ...string) config.ProviderConfig {
		p := config.ProviderConfig{Name: name, API: "soma", APIKey: "test-key", BaseURL: "http://127.0.0.1:1"}
		for _, id := range ids {
			p.Models = append(p.Models, config.ModelInfo{ID: id})
		}
		return p
	}
	m.o.Config.Providers = map[string]config.ProviderConfig{
		"demo": provider("demo", "m",
			"gpt-6.1-sol", "gpt-6.2-sol", "gpt-99-sol-preview",
			"gpt-6.3-astra", "gpt-6-astra",
			"claude-opus-4-5-20251101", "claude-opus-5-5", "claude-opus-5",
			"future-red-giant-4-10", "future-red-giant-4.9",
			"future-pulsar-5", "future-flare-100",
			"future-9.99-blue-comet", "future-10.9-blue-comet", "future-10.10.2-blue-comet", "future-10.10.11-blue-comet",
			"orbit", "future-1-orbit", "future-2-orbit",
			"future-3-pulsar", "another-4-pulsar",
			"future-3-quasar", "future-3.0-quasar",
			"future-99-flare", "future-7-flare"),
		"other": provider("other", "future-1-flare"),
	}
	for _, tc := range []struct {
		query, want, failureContains string
		wantFallbackNote             bool
	}{
		{query: "sol", want: "gpt-6.2-sol"},
		{query: "astra", want: "gpt-6.3-astra"},
		{query: "opus", want: "claude-opus-5-5"},
		{query: "red-giant", want: "future-red-giant-4-10"},
		{query: "Blue-Comet", want: "future-10.10.11-blue-comet"},
		{query: "soul", failureContains: "Available:"},
		{query: "orbit", want: "orbit", wantFallbackNote: true},
		{query: "demo/gpt-6.1-sol", want: "gpt-6.1-sol"},
		{query: "gpt-6-astra", want: "gpt-6-astra", wantFallbackNote: true},
		{query: "99-sol", want: "gpt-99-sol-preview", wantFallbackNote: true},
		{query: "flare", failureContains: "other/future-1-flare"},
		{query: "pulsar", failureContains: "Several models match"},
		{query: "quasar", failureContains: "Several models match"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			l, note, failure := m.resolve(Definition{}, tc.query, "", false)
			if tc.failureContains != "" {
				if !strings.Contains(failure, tc.failureContains) {
					t.Fatalf("got model %q and error %q; want error containing %q", l.info.ID, failure, tc.failureContains)
				}
			} else if failure != "" || l.pc.Name != "demo" || l.info.ID != tc.want {
				t.Fatalf("got model %q/%q and error %q; want demo/%s", l.pc.Name, l.info.ID, failure, tc.want)
			}
			if tc.wantFallbackNote && !strings.Contains(note, "not found — using") || !tc.wantFallbackNote && note != "" {
				t.Fatalf("got note %q; want fallback note: %t", note, tc.wantFallbackNote)
			}
		})
	}
}

func TestNewSubagentRejectsAnUnavailableExplicitModel(t *testing.T) {
	m := delegationManager(t, 1)
	m.o.Config.Providers = map[string]config.ProviderConfig{
		"demo": {Name: "demo", API: "soma", APIKey: "test-key", BaseURL: "http://127.0.0.1:1", Models: []config.ModelInfo{{ID: "parent"}}},
	}
	m.o.Config.Settings.DefaultWorkerModel = "demo/parent"
	_, _, failure := m.resolve(Definition{}, "absent/missing", "", false)
	if failure == "" {
		t.Fatal("explicit unknown model did not fail")
	}
}
