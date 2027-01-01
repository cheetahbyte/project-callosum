package subagent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/agentdef"
	"github.com/cheetahbyte/axon/internal/check"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
	somaconfig "github.com/cheetahbyte/soma/pkg/config"
)

func TestChildFileToolMenus(t *testing.T) {
	m := &Manager{childTools: map[string]core.Tool{}}
	for _, name := range []string{"read", "write", "ls", "bash", "image", "edit", "grep", "find"} {
		m.childTools[name] = delegationTool(name)
	}
	for _, names := range [][]string{nil, {"*"}, {"read", "ls", "write"}} {
		var got []string
		for _, tool := range m.selectTools(Definition{Tools: names}) {
			got = append(got, tool.Spec().Name)
		}
		want := []string{"bash", "edit", "find", "grep", "image"}
		if len(names) == 3 {
			want = []string{"ls", "read", "write"}
		}
		if !slices.Equal(got, want) {
			t.Errorf("tools %v: got %v, want %v", names, got, want)
		}
	}
}

type delegationProvider func(core.Request) core.Message

func (p delegationProvider) Stream(_ context.Context, req core.Request, _ func(core.Delta)) (core.Message, error) {
	return p(req), nil
}

type delegationTool string

func (t delegationTool) Spec() core.ToolSpec {
	return core.ToolSpec{Name: string(t), Schema: json.RawMessage(`{"type":"object"}`)}
}
func (t delegationTool) Run(context.Context, core.ToolEnv, json.RawMessage) core.ToolResult {
	return core.TextResult("ok")
}

func delegationManager(t *testing.T, slots int) *Manager {
	t.Helper()
	home, cwd := t.TempDir(), t.TempDir()
	t.Setenv("AXON_HOME", home)
	cfg := &config.Config{Root: home, Config: &somaconfig.Config{Root: home}}
	m := New(Options{Config: cfg, Cwd: cwd, ParentLog: session.Create(home, cwd, ""), MaxRunning: slots,
		Definitions: []Definition{{Name: "lead", Enabled: true, Tools: []string{"read"}}, {Name: "worker", Enabled: true, Tools: []string{"*"}}},
		Tools:       []core.Tool{delegationTool("read"), delegationTool("write")}, ParentModel: func() (string, string) { return "demo/m", "off" },
	})
	t.Cleanup(m.Close)
	return m
}

// Register a real agent without running a model request. The tests drive the
// scheduler and completion transitions directly; no remote service is needed.
func delegationChild(t *testing.T, m *Manager, d Definition, p core.Provider) *child {
	t.Helper()
	log := session.Create(m.o.Config.Root, m.o.Cwd, m.o.ParentLog.ID())
	if err := log.Append(session.Entry{Kind: session.KindSubagent, Source: d.Name}); err != nil {
		t.Fatal(err)
	}
	c := &child{id: log.ID(), defName: d.Name, display: d.Name, path: log.Path(), canDelegate: d.Name == "lead"}
	l := launch{def: d, log: log, provider: p, info: config.ModelInfo{ID: "m"}, pc: config.ProviderConfig{Name: "demo"}}
	a := m.newAgent(c, l, false)
	c.begin(m.slots, false)
	_, c.cancel = context.WithCancel(context.Background())
	c.agent, c.log, c.base = a, log, log.Usage()
	m.children[c.id] = c
	m.active++
	return c
}

func TestOnlyBackgroundRunsOfferAskParent(t *testing.T) {
	m := delegationManager(t, 1)
	log := session.Create(m.o.Config.Root, m.o.Cwd, m.o.ParentLog.ID())
	c := &child{id: log.ID()}
	l := launch{def: m.o.Definitions[1], log: log}
	for _, background := range []bool{true, false} {
		a := m.newAgent(c, l, background)
		hasAsk := slices.ContainsFunc(a.Specs(), func(s core.ToolSpec) bool { return s.Name == "ask_parent" })
		if hasAsk != background {
			t.Errorf("background=%t: ask_parent available=%t", background, hasAsk)
		}
	}
}

func TestLegacyDelegateDefinitionCannotGrantCapability(t *testing.T) {
	m := delegationManager(t, 8)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "custom.md"), []byte("---\ndelegate: true\n---\nTask"), 0o600); err != nil {
		t.Fatal(err)
	}
	defs, warnings := agentdef.LoadDefinitions([]string{dir})
	if len(warnings) != 0 {
		t.Fatal(warnings)
	}
	i := slices.IndexFunc(defs, func(d Definition) bool { return d.Name == "custom" })
	if i < 0 {
		t.Fatal("custom definition was not loaded")
	}
	c := delegationChild(t, m, defs[i], nil)
	if c.delegates != nil {
		t.Fatal("legacy definition granted delegation")
	}
}

func TestWorkersRemainLeavesEvenWithCapability(t *testing.T) {
	m := delegationManager(t, 8)
	lead := delegationChild(t, m, m.o.Definitions[0], nil)
	worker := delegationChild(t, lead.delegates, m.o.Definitions[0], delegationProvider(func(req core.Request) core.Message {
		for _, spec := range req.Tools {
			if parentTools[spec.Name] {
				t.Errorf("leaf received %s", spec.Name)
			}
		}
		return core.Message{Blocks: []core.Block{{Type: core.BlockText, Text: "done"}}}
	}))
	if err := worker.agent.Run(context.Background(), core.Message{Role: core.RoleUser, Blocks: []core.Block{{Type: core.BlockText, Text: "work"}}}); err != nil {
		t.Fatal(err)
	}
	if worker.delegates != nil {
		t.Fatal("worker gained a delegation manager")
	}
}

func TestDelegationDoesNotWidenToolsOrReadOnlyMode(t *testing.T) {
	m := delegationManager(t, 8)
	m.o.ReadOnly = func() bool { return true }
	lead := delegationChild(t, m, m.o.Definitions[0], nil)
	worker := delegationChild(t, lead.delegates, m.o.Definitions[1], delegationProvider(func(req core.Request) core.Message {
		for _, spec := range req.Tools {
			if spec.Name == "write" {
				t.Error("worker gained write outside lead scope")
			}
		}
		return core.Message{Blocks: []core.Block{{Type: core.BlockText, Text: "done"}}}
	}))
	if !worker.agent.ReadOnly() {
		t.Fatal("worker widened read-only mode")
	}
	if err := worker.agent.Run(context.Background(), core.Message{Role: core.RoleUser, Blocks: []core.Block{{Type: core.BlockText, Text: "work"}}}); err != nil {
		t.Fatal(err)
	}
}

func TestWorkerKeepsParentFence(t *testing.T) {
	m := delegationManager(t, 8)
	lead := delegationChild(t, m, m.o.Definitions[0], nil)
	fence := &check.Fence{Repo: m.o.Cwd, Paths: []string{m.o.Cwd + "/owned.go"}}
	lead.agent.SetFence(fence)
	worker := delegationChild(t, lead.delegates, m.o.Definitions[1], nil)
	if worker.agent.Fence() != fence {
		t.Fatal("worker lost parent's scope fence")
	}
}

func TestNestedBackgroundRequestsAreRejectedBeforeResume(t *testing.T) {
	m := delegationManager(t, 8)
	lead := delegationChild(t, m, m.o.Definitions[0], nil)
	background := true
	for _, resume := range []string{"", lead.id} {
		r := lead.delegates.spawn(context.Background(), spawnArgs{Type: "worker", Resume: resume, Background: &background}, m.o.Cwd)
		if !r.IsError || !strings.Contains(r.Blocks[0].Text, "foreground") {
			t.Fatalf("resume=%q: %+v", resume, r)
		}
	}
}

func TestResumeCannotCrossOwnershipOrPromoteALeaf(t *testing.T) {
	m := delegationManager(t, 8)
	lead := delegationChild(t, m, m.o.Definitions[0], nil)
	worker := delegationChild(t, lead.delegates, m.o.Definitions[0], nil)
	other := delegationChild(t, m, m.o.Definitions[0], nil)
	for _, owner := range []*Manager{m, other.delegates} {
		r := owner.resume(context.Background(), spawnArgs{Resume: worker.id})
		if !r.IsError || !strings.Contains(r.Blocks[0].Text, "not found") {
			t.Fatalf("cross-owner resume: %+v", r)
		}
	}
	r := m.result(worker.id)
	if !r.IsError {
		t.Fatal("root retrieved a leaf's private result")
	}
	if r := other.delegates.result(worker.id); !r.IsError {
		t.Fatal("sibling retrieved leaf result")
	}
}

func awaitDelegation(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatal("delegation deadlocked")
	}
}

func TestConcurrentNestedWaitsYieldOnePermitAndReacquireOnce(t *testing.T) {
	m := delegationManager(t, 1)
	lead := delegationChild(t, m, m.o.Definitions[0], nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first, second := lead.delegates.yieldParent(ctx), lead.delegates.yieldParent(ctx)
	// A leaf must run despite the lead occupying the only permit initially.
	if !m.slots.tryAcquire() {
		t.Fatal("waiting lead retained its permit")
	}
	if m.slots.tryAcquire() {
		t.Fatal("concurrent waits released a second permit")
	}
	returned := make(chan struct{})
	go func() { first(); close(returned) }()
	select {
	case <-returned:
		t.Fatal("parent resumed before the other leaf finished")
	default:
	}
	m.slots.release()
	second()
	awaitDelegation(t, returned)
	if m.slots.tryAcquire() {
		t.Fatal("parent did not reacquire its permit")
	}
	lead.release(m.slots)
	if !m.slots.tryAcquire() {
		t.Fatal("parent leaked its permit")
	}
	if m.slots.tryAcquire() {
		t.Fatal("parent reacquired/released more than one permit")
	}
}

func TestEightWaitingLeadsCanRunTheirLeaves(t *testing.T) {
	m := delegationManager(t, 8)
	var leaves []func()
	for range 8 {
		c := delegationChild(t, m, m.o.Definitions[0], nil)
		leaves = append(leaves, c.delegates.yieldParent(context.Background()))
	}
	for range 8 {
		if !m.slots.tryAcquire() {
			t.Fatal("leaf cannot run")
		}
	}
	if m.slots.tryAcquire() {
		t.Fatal("tree exceeded eight running slots")
	}
	done := make(chan struct{}, 8)
	for _, leave := range leaves {
		go func() { leave(); done <- struct{}{} }()
	}
	for range 8 {
		m.slots.release()
	}
	for range 8 {
		awaitDelegation(t, done)
	}
	if m.slots.tryAcquire() {
		t.Fatal("resumed leads exceeded budget")
	}
}

func TestNestedUsageMovesToRootExactlyOnce(t *testing.T) {
	m := delegationManager(t, 8)
	lead := delegationChild(t, m, m.o.Definitions[0], nil)
	leaf := delegationChild(t, lead.delegates, m.o.Definitions[1], nil)
	addUsage := func(log *session.Log, n int) {
		t.Helper()
		u := core.Usage{Input: n}
		if err := log.Append(session.Entry{Kind: session.KindUsage, Usage: &u}); err != nil {
			t.Fatal(err)
		}
	}
	addUsage(lead.log, 3)
	addUsage(leaf.log, 7)
	if got := m.Usage().Input; got != 10 {
		t.Fatalf("live usage=%d", got)
	}
	lead.delegates.finish(context.Background(), leaf, leaf.agent, nil)
	if got := m.Usage().Input; got != 10 {
		t.Fatalf("completed leaf usage=%d", got)
	}
	m.finish(context.Background(), lead, lead.agent, nil)
	if got := m.Usage().Input; got != 10 {
		t.Fatalf("completed tree usage=%d", got)
	}
	if got := m.o.ParentLog.Usage().Input; got != 10 {
		t.Fatalf("persisted usage=%d", got)
	}
}

func TestSnapshotsExposeParentIDsWithoutSharingResultOwnership(t *testing.T) {
	m := delegationManager(t, 8)
	lead := delegationChild(t, m, m.o.Definitions[0], nil)
	leaf := delegationChild(t, lead.delegates, m.o.Definitions[1], nil)
	infos := m.Snapshot(nil)
	if len(infos) != 2 {
		t.Fatalf("snapshot=%+v", infos)
	}
	for _, info := range infos {
		want := ""
		if info.ID == leaf.id {
			want = lead.id
		}
		if info.ParentID != want {
			t.Fatalf("%s parent=%q want %q", info.ID, info.ParentID, want)
		}
	}
}
