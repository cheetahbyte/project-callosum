package subagent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

func TestSpawnAndResumePreserveOriginalDelegationCapability(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	for _, original := range []bool{false, true} {
		for _, disk := range []bool{false, true} {
			name := "worker"
			if original {
				name = "delegator"
			}
			if disk {
				name += "/disk"
			} else {
				name += "/memory"
			}
			t.Run(name, func(t *testing.T) {
				m := delegationManager(t, 1)
				m.o.Config.Providers = map[string]config.ProviderConfig{"demo": {Name: "demo", API: "soma", APIKey: "test-key", BaseURL: "http://127.0.0.1:1", Models: []config.ModelInfo{{ID: "m"}}}}
				m.o.Inject = func(string, string, func()) {}
				// Keep every run queued: exercise real spawn/resume without network I/O.
				if !m.slots.tryAcquire() {
					t.Fatal("could not reserve slot")
				}
				defer m.slots.release()
				r := m.spawn(context.Background(), spawnArgs{Type: "worker", CanDelegate: original}, m.o.Cwd)
				if r.IsError {
					t.Fatal(r)
				}
				var c *child
				for _, candidate := range m.children {
					c = candidate
				}
				if c == nil {
					t.Fatal("spawn registered no child")
				}
				stop := func() {
					t.Helper()
					if !m.Stop(c.id) {
						t.Fatal("could not stop queued child")
					}
					m.awaitForeground(context.Background(), c.runState)
				}
				stop()
				if (c.delegates != nil) != original {
					t.Fatal("spawn did not apply capability")
				}
				e, ok, err := session.FindEntry(c.path, session.KindSubagent)
				if err != nil || !ok || e.CanDelegate != original {
					t.Fatalf("persisted capability: %+v %v", e, err)
				}
				if disk {
					delete(m.children, c.id)
				}
				// The opposite argument must neither elevate nor revoke on resume.
				r = m.resume(context.Background(), spawnArgs{Resume: c.id, CanDelegate: !original})
				if r.IsError {
					t.Fatal(r)
				}
				c = m.children[c.id]
				stop()
				if (c.delegates != nil) != original {
					t.Fatal("resume changed original capability")
				}
			})
		}
	}
}

func TestWorkersCannotRequestDelegationAtSpawnOrResume(t *testing.T) {
	m := delegationManager(t, 8)
	lead := delegationChild(t, m, m.o.Definitions[0], nil)
	for _, resume := range []string{"", "missing"} {
		r := lead.delegates.spawn(context.Background(), spawnArgs{Type: "worker", CanDelegate: true, Resume: resume}, m.o.Cwd)
		if !r.IsError || !strings.Contains(r.Blocks[0].Text, "cannot delegate") {
			t.Fatalf("resume=%q: %+v", resume, r)
		}
	}
}

func TestAgentCapabilityIsRootOnlyBooleanWithFalseDefault(t *testing.T) {
	m := delegationManager(t, 8)
	lead := delegationChild(t, m, m.o.Definitions[0], nil)
	for _, manager := range []*Manager{m, lead.delegates} {
		var schema struct {
			Properties map[string]struct {
				Type    string
				Default bool
			}
		}
		if err := json.Unmarshal(manager.agentSpec().Schema, &schema); err != nil {
			t.Fatal(err)
		}
		prop, present := schema.Properties["can_delegate"]
		if present != (manager == m) {
			t.Fatal("capability must only be advertised to root")
		}
		if present && (prop.Type != "boolean" || prop.Default) {
			t.Fatalf("capability schema: %+v", prop)
		}
	}
	tool := agentTool{m: m}
	r := tool.Run(context.Background(), core.ToolEnv{Cwd: m.o.Cwd}, json.RawMessage(`{"can_delegate":"true"}`))
	if !r.IsError {
		t.Fatal("accepted non-boolean capability")
	}
	var args spawnArgs
	if err := json.Unmarshal([]byte(`{}`), &args); err != nil || args.CanDelegate {
		t.Fatal("omitted capability did not default to false")
	}
}
