//go:build darwin || linux

package hosted_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/mcp/mcptest"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// The test binary doubles as the MCP server a definition starts.
func init() { mcptest.Main() }

// managed is a paired Mac and the personal host whose assistants it manages.
// No management action may reach a model.
type managed struct {
	*durableEnv
	host *personalHost
	home string
	mac  *client.Client
}

func newManaged(ctx context.Context, t *testing.T) *managed {
	t.Helper()
	e := newDurableEnv(t, func(int, *somaSession) { t.Error("management started model work") })
	m := &managed{durableEnv: e, home: t.TempDir()}
	rt := runtime.New(runtime.Options{DataDir: e.dataDir, Workspace: e.workspace, UserHome: m.home})
	th := serveHost(t, e.path, hosted.Options{Runtime: rt, Remote: &hosted.RemoteConfig{Address: "127.0.0.1:0"}})
	m.host = &personalHost{testHost: th, rt: rt, base: "https://" + th.host.RemoteAddr()}
	m.mac = remoteClient(t, m.host.base, e.pairDevice(ctx, "mac"))
	return m
}

// manage performs an action that must succeed and decodes its view.
func manage[T any](ctx context.Context, t *testing.T, c *client.Client, req wire.ManageRequest) T {
	t.Helper()
	raw, err := c.ManageAssistants(ctx, req)
	if err != nil {
		t.Fatalf("%s: %v", req.Action, err)
	}
	var view T
	if err = json.Unmarshal(raw, &view); err != nil {
		t.Fatalf("%s returned %s: %v", req.Action, raw, err)
	}
	return view
}

func (m *managed) do(ctx context.Context, req wire.ManageRequest) {
	m.t.Helper()
	manage[struct{}](ctx, m.t, m.mac, req)
}

func (m *managed) create(ctx context.Context, name string) string {
	m.t.Helper()
	return manage[runtime.AssistantDetailView](ctx, m.t, m.mac, wire.ManageRequest{Action: wire.ManageCreate, Name: name}).Assistant.ID
}

func (m *managed) detail(ctx context.Context, id string) runtime.AssistantDetailView {
	m.t.Helper()
	return manage[runtime.AssistantDetailView](ctx, m.t, m.mac, wire.ManageRequest{Action: wire.ManageDetail, ID: id})
}

func (m *managed) refused(ctx context.Context, req wire.ManageRequest, code wire.ErrorCode) string {
	m.t.Helper()
	_, err := m.mac.ManageAssistants(ctx, req)
	wantCode(m.t, string(req.Action), err, code)
	return err.Error()
}

func TestManageAvatarV2PreservesArtNotIdentity(t *testing.T) {
	ctx := testCtx(t)
	m := newManaged(ctx, t)
	target := m.create(ctx, "ada")
	other := m.create(ctx, "bear")
	art, err := os.ReadFile("../../testdata/avatar/bear.json")
	if err != nil {
		t.Fatal(err)
	}
	m.do(ctx, wire.ManageRequest{Action: wire.ManageAvatar, ID: target, Avatar: art})
	if m.detail(ctx, other).Assistant.Avatar.Chosen {
		t.Fatal("art ID selected an unrelated assistant")
	}
	look := m.detail(ctx, target).Assistant.Avatar
	if !look.Chosen || look.Shape != "custom" || look.Material != "soft" || look.Color != "#a8693f" {
		t.Fatalf("unexpected render settings: %+v", look)
	}
	var want, got map[string]any
	if err := json.Unmarshal(art, &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(dump(look.CustomAvatar)), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("paired Apply changed the design: %v", got)
	}
}

func TestManageAssistantsWithoutStartingWork(t *testing.T) {
	ctx := testCtx(t)
	m := newManaged(ctx, t)
	ada := m.create(ctx, "ada")
	m.refused(ctx, wire.ManageRequest{Action: wire.ManageCreate, Name: "ada"}, wire.CodeManageRefused)
	m.refused(ctx, wire.ManageRequest{Action: wire.ManageCreate, Name: " ada"}, wire.CodeInvalidRequest)

	m.do(ctx, wire.ManageRequest{Action: wire.ManageRemember, ID: ada, Text: "Prefers tea."})
	m.do(ctx, wire.ManageRequest{Action: wire.ManageAvatar, ID: ada, Avatar: json.RawMessage(`{"shape":"mug","material":"glass","color":"#3b82f6"}`)})
	m.refused(ctx, wire.ManageRequest{Action: wire.ManageAvatar, ID: ada, Avatar: json.RawMessage(`{"shape":"skull","material":"glass","color":"#3b82f6"}`)}, wire.CodeInvalidRequest)

	// The host's own clients see what the paired one saved.
	local, err := m.host.rt.ReadAssistant(ctx, "ada")
	if err != nil || dump(local) != dump(m.detail(ctx, ada)) {
		t.Fatalf("detail = %s\nlocal = %s, %v", dump(m.detail(ctx, ada)), dump(local), err)
	}
	if !strings.Contains(local.Memory.Text, "Prefers tea.") || local.Assistant.Avatar.Shape != "mug" || !local.Assistant.Avatar.Chosen {
		t.Fatalf("saved assistant = %s", dump(local))
	}

	m.do(ctx, wire.ManageRequest{Action: wire.ManageRemove, ID: ada})
	for _, req := range []wire.ManageRequest{
		{Action: wire.ManageDetail, ID: ada},
		{Action: wire.ManageRemove, ID: ada},
		{Action: wire.ManageRemember, ID: ada, Text: "x"},
		{Action: wire.ManageProfile, ID: ada},
		{Action: wire.ManageAssign, ID: ada, Objective: "x"},
		{Action: wire.ManageDetail, ID: "ada"}, // a name is not an ID
	} {
		m.refused(ctx, req, wire.CodeUnknownAssistant)
	}
	if list, err := m.mac.Assistants(ctx); err != nil || len(list.Assistants) != 0 {
		t.Fatalf("assistants after removal = %s, %v", dump(list), err)
	}
}

func TestManageProfileRefusesStaleEdits(t *testing.T) {
	ctx := testCtx(t)
	m := newManaged(ctx, t)
	skill := filepath.Join(m.home, ".agents", "skills", "review")
	if err := os.MkdirAll(skill, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: review\ndescription: Reviews\n---\nReview.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ada := m.create(ctx, "ada")
	read := wire.ManageRequest{Action: wire.ManageProfile, ID: ada}
	loaded := manage[runtime.AssistantProfileView](ctx, t, m.mac, read)
	if loaded.Skills == nil || len(loaded.Skills) != 0 || !slices.Equal(loaded.Available, []string{"review"}) || loaded.Revision == "" {
		t.Fatalf("new profile = %s", dump(loaded))
	}
	save := wire.ManageRequest{Action: wire.ManageSetProfile, ID: ada, Instructions: new("Be brief."), Skills: []string{}, Revision: loaded.Revision}
	saved := manage[runtime.AssistantProfileView](ctx, t, m.mac, save)
	if saved.Instructions != "Be brief." || len(saved.Skills) != 0 || saved.Revision == loaded.Revision {
		t.Fatalf("saved profile = %s", dump(saved))
	}

	// The host's user edits meanwhile; the Mac still holds what it saved.
	if err := m.host.rt.SetAssistantProfile(ctx, ada, runtime.AssistantProfile{Instructions: "Be thorough."}); err != nil {
		t.Fatal(err)
	}
	save.Instructions, save.Revision = new("Overwrite."), saved.Revision
	if msg := m.refused(ctx, save, wire.CodeProfileChanged); !strings.Contains(msg, "load it again") {
		t.Errorf("stale save = %q", msg)
	}
	save.Revision = ""
	m.refused(ctx, save, wire.CodeInvalidRequest) // no unchecked overwrite
	current := manage[runtime.AssistantProfileView](ctx, t, m.mac, read)
	if current.Instructions != "Be thorough." {
		t.Fatalf("profile after refused saves = %s", dump(current))
	}
	save.Revision, save.Skills = current.Revision, []string{"absent"}
	m.refused(ctx, save, wire.CodeInvalidRequest)
	save.Instructions, save.Skills = new(""), []string{}
	if cleared := manage[runtime.AssistantProfileView](ctx, t, m.mac, save); cleared.Instructions != "" || len(cleared.Skills) != 0 {
		t.Fatalf("cleared profile = %s", dump(cleared))
	}
	save.Instructions = new(strings.Repeat("x", 300<<10))
	save.Revision = manage[runtime.AssistantProfileView](ctx, t, m.mac, read).Revision
	if msg := m.refused(ctx, save, wire.CodeInvalidRequest); !strings.Contains(msg, "bytes") {
		t.Errorf("oversized instructions = %q", msg)
	}
}

func TestManageAssignmentsStayWithTheirAssistantAndWorkspace(t *testing.T) {
	ctx := testCtx(t)
	m := newManaged(ctx, t)
	ada, bob := m.create(ctx, "ada"), m.create(ctx, "bob")
	project, err := m.host.rt.CreateProject(ctx, "garden")
	if err != nil {
		t.Fatal(err)
	}
	list := manage[runtime.ProjectsView](ctx, t, m.mac, wire.ManageRequest{Action: wire.ManageProjects})
	if len(list.Projects) != 1 || list.Projects[0].ID != project.ID {
		t.Fatalf("projects = %s", dump(list))
	}
	join := wire.ManageRequest{Action: wire.ManageAddProject, ID: ada, ProjectID: project.ID}
	m.do(ctx, join)
	m.refused(ctx, join, wire.CodeManageRefused)
	m.do(ctx, wire.ManageRequest{Action: wire.ManageAssign, ID: ada, Objective: "Water the plants"})

	view := m.detail(ctx, ada)
	if len(view.Projects) != 1 || view.Projects[0].ID != project.ID || len(view.Responsibilities) != 1 || view.Responsibilities[0].Workspace != m.workspace {
		t.Fatalf("assignments = %s; want them in %s", dump(view), m.workspace)
	}
	if other := m.detail(ctx, bob); len(other.Projects) != 0 || len(other.Responsibilities) != 0 {
		t.Fatalf("bob = %s", dump(other))
	}
	end := wire.ManageRequest{Action: wire.ManageEnd, ID: bob, ResponsibilityID: view.Responsibilities[0].ID}
	m.refused(ctx, end, wire.CodeManageRefused) // it is ada's
	elsewhere, err := runtime.New(runtime.Options{DataDir: m.dataDir, Workspace: t.TempDir()}).Assign(ctx, ada, "Another checkout")
	if err != nil {
		t.Fatal(err)
	}
	m.refused(ctx, wire.ManageRequest{Action: wire.ManageEnd, ID: ada, ResponsibilityID: elsewhere.ID}, wire.CodeManageRefused)
	for _, r := range m.detail(ctx, ada).Responsibilities {
		if r.Ended != nil {
			t.Fatalf("a refused end ended %s", dump(r))
		}
	}
	m.refused(ctx, wire.ManageRequest{Action: wire.ManageRemove, ID: ada}, wire.CodeManageRefused) // in use

	end.ID = ada
	m.do(ctx, end)
	m.refused(ctx, end, wire.CodeManageRefused)
	leave := wire.ManageRequest{Action: wire.ManageRemoveProject, ID: ada, ProjectID: project.ID}
	m.do(ctx, leave)
	m.refused(ctx, leave, wire.CodeManageRefused)
	view = m.detail(ctx, ada)
	i := slices.IndexFunc(view.Responsibilities, func(r runtime.ResponsibilityItem) bool { return r.ID == end.ResponsibilityID })
	if len(view.Projects) != 0 || i < 0 || view.Responsibilities[i].Ended == nil {
		t.Fatalf("after ending = %s", dump(view))
	}
}

// definition describes the fake MCP server, which logs its starts to log.
func definition(t *testing.T, name, mode string) (raw json.RawMessage, log string) {
	t.Helper()
	log = filepath.Join(t.TempDir(), "server.log")
	raw, err := json.Marshal(map[string]any{
		"name": name, "command": []string{os.Args[0]}, "start_timeout_seconds": 60,
		"env": map[string]string{mcptest.ModeEnv: mode, mcptest.LogEnv: log, "EXAMPLE_SECRET": "fixture-secret"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw, log
}

func started(t *testing.T, log string) bool {
	t.Helper()
	data, err := os.ReadFile(log) //nolint:gosec // G304: definition chose this path under t.TempDir.
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Contains(string(data), "start pid=")
}

// storedDefinitions are the private copies in the host's data directory.
func (m *managed) storedDefinitions() []string {
	m.t.Helper()
	files, err := filepath.Glob(filepath.Join(m.dataDir, "integrations", "*"))
	if err != nil {
		m.t.Fatal(err)
	}
	return files
}

func TestManageIntegrationsStartOnlyWhatIsTested(t *testing.T) {
	ctx := testCtx(t)
	m := newManaged(ctx, t)
	ada := m.create(ctx, "ada")
	raw, log := definition(t, "notes", mcptest.ModeDefault)
	call := func(req wire.ManageRequest) runtime.IntegrationsView {
		t.Helper()
		data, err := m.mac.ManageAssistants(ctx, req)
		if err != nil {
			t.Fatalf("%s: %v", req.Action, err)
		}
		if strings.Contains(string(data), "fixture-secret") || strings.Contains(string(data), m.dataDir) || strings.Contains(string(data), os.Args[0]) {
			t.Fatalf("%s returned the definition: %s", req.Action, data)
		}
		var view runtime.IntegrationsView
		if err = json.Unmarshal(data, &view); err != nil {
			t.Fatal(err)
		}
		return view
	}
	add := wire.ManageRequest{Action: wire.ManageAddIntegration, Definition: raw}
	if view := call(add); len(view.Servers) != 1 || view.Servers[0].Name != "notes" || len(view.Tools) != 0 {
		t.Fatalf("added = %s", dump(view))
	}
	m.refused(ctx, add, wire.CodeManageRefused) // the name is taken
	for _, bad := range []string{`{"name":"other"}`, `"/tmp/definition.json"`, `{"name":"other","command":["/bin/x"],"env":{"K":"fixture-secret"},"extra":1}`} {
		if msg := m.refused(ctx, wire.ManageRequest{Action: wire.ManageAddIntegration, Definition: json.RawMessage(bad)}, wire.CodeManageRefused); strings.Contains(msg, "fixture-secret") || strings.Contains(msg, m.dataDir) {
			t.Errorf("refusal quotes the definition or its path: %s", msg)
		}
	}
	files := m.storedDefinitions()
	if len(files) != 1 {
		t.Fatalf("stored definitions = %v, want only the registered one", files)
	}
	if info, err := os.Stat(files[0]); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("stored definition = %v, %v; want it private", info, err)
	}

	if view := call(wire.ManageRequest{Action: wire.ManageAssignIntegration, ID: ada, Server: "notes"}); !slices.Equal(view.Servers[0].AssistantIDs, []string{ada}) {
		t.Fatalf("assigned = %s", dump(view))
	}
	call(wire.ManageRequest{Action: wire.ManageIntegrations})
	if started(t, log) {
		t.Fatal("an action other than a test started the server")
	}
	if view := call(wire.ManageRequest{Action: wire.ManageTestIntegration, Server: "notes"}); !slices.Equal(view.Tools, mcptest.Tools) || !started(t, log) {
		t.Fatalf("tested = %s", dump(view))
	}
	if view := call(wire.ManageRequest{Action: wire.ManageUnassignIntegration, ID: ada, Server: "notes"}); len(view.Servers[0].AssistantIDs) != 0 {
		t.Fatalf("unassigned = %s", dump(view))
	}
	remove := wire.ManageRequest{Action: wire.ManageRemoveIntegration, Server: "notes"}
	if view := call(remove); len(view.Servers) != 0 || len(m.storedDefinitions()) != 0 {
		t.Fatalf("removed = %s, stored %v", dump(view), m.storedDefinitions())
	}
	m.refused(ctx, remove, wire.CodeManageRefused)
}

func TestManageRemovingAnIntegrationKeepsTheUsersOwnFile(t *testing.T) {
	ctx := testCtx(t)
	m := newManaged(ctx, t)
	raw, _ := definition(t, "notes", mcptest.ModeDefault)
	own := filepath.Join(t.TempDir(), "notes.json")
	if err := os.WriteFile(own, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.host.rt.Integrations(ctx, "add", own, ""); err != nil {
		t.Fatal(err)
	}
	manage[runtime.IntegrationsView](ctx, t, m.mac, wire.ManageRequest{Action: wire.ManageRemoveIntegration, Server: "notes"})
	if _, err := os.Stat(own); err != nil {
		t.Fatalf("the user's definition: %v", err)
	}
}

func TestManageRevocationRefusesChangesAndStopsAServerTest(t *testing.T) {
	ctx := testCtx(t)
	m := newManaged(ctx, t)
	ada := m.create(ctx, "ada")
	raw, log := definition(t, "slow", mcptest.ModeSlowStart)
	manage[runtime.IntegrationsView](ctx, t, m.mac, wire.ManageRequest{Action: wire.ManageAddIntegration, Definition: raw})
	tested := make(chan error, 1)
	go func() {
		_, err := m.mac.ManageAssistants(ctx, wire.ManageRequest{Action: wire.ManageTestIntegration, Server: "slow"})
		tested <- err
	}()
	for !started(t, log) {
		select {
		case err := <-tested:
			t.Fatalf("the test ended early: %v", err)
		case <-ctx.Done():
			t.Fatal("the server did not start")
		case <-time.After(5 * time.Millisecond):
		}
	}

	// Returns while the server still starts: a test does not hold it up.
	if err := client.New(m.path).RevokeClient(ctx, "mac"); err != nil {
		t.Fatal(err)
	}
	wantCode(t, "revoked test", receive(ctx, t, tested), wire.CodeRevoked)
	m.refused(ctx, wire.ManageRequest{Action: wire.ManageRemember, ID: ada, Text: "too late"}, wire.CodeRevoked)
	m.refused(ctx, wire.ManageRequest{Action: wire.ManageDetail, ID: ada}, wire.CodeRevoked)
	if v, err := m.host.rt.ReadAssistantByID(ctx, ada); err != nil || strings.Contains(v.Memory.Text, "too late") {
		t.Fatalf("after revocation = %s, %v", dump(v), err)
	}
}

func TestManageRefusesAnythingButOneExactAction(t *testing.T) {
	ctx := testCtx(t)
	m := newManaged(ctx, t)
	ada := m.create(ctx, "ada")
	for _, req := range []wire.ManageRequest{
		{},
		{Action: "shell", Text: "id"},
		{Action: wire.ManageDetail},
		{Action: wire.ManageProjects, ID: ada},
		{Action: wire.ManageRemember, ID: ada, Text: "x", Name: "ada"},
		{Action: wire.ManageSetProfile, ID: ada, Instructions: new("x"), Revision: "r"}, // no skills
	} {
		m.refused(ctx, req, wire.CodeInvalidRequest)
	}
	path := []byte(`{"action":"assign","id":"` + ada + `","objective":"x","workspace":"/Users/leo/checkout"}`)
	if status := rawStatus(ctx, t, m.path, "/v1/assistants/manage", path); status != 400 {
		t.Errorf("a client's checkout was accepted: HTTP %d", status)
	}
	if view := m.detail(ctx, ada); len(view.Responsibilities) != 0 || view.Memory.Text != "" {
		t.Fatalf("a refused request changed %s", dump(view))
	}

	inMemory, _, _ := setup(t, hosted.Options{}, []string{"unused"})
	_, err := client.New(inMemory).ManageAssistants(ctx, wire.ManageRequest{Action: wire.ManageProjects})
	wantCode(t, "in-memory host", err, wire.CodeInvalidRequest)
}

func TestManageMemoryRequiresCurrentRevision(t *testing.T) {
	ctx := testCtx(t)
	m := newManaged(ctx, t)
	id := m.create(ctx, "ada")
	save := wire.ManageRequest{Action: wire.ManageSetMemory, ID: id, Memory: new("hello")}
	m.refused(ctx, save, wire.CodeInvalidRequest)
	save.Revision = m.detail(ctx, id).Memory.Revision
	m.do(ctx, save)
	save.Memory = new("")
	m.refused(ctx, save, wire.CodeMemoryChanged)
	saved := m.detail(ctx, id).Memory
	if saved.Text != "hello" {
		t.Fatal(saved)
	}
	save.Revision = saved.Revision
	m.do(ctx, save)
	if got := m.detail(ctx, id).Memory.Text; got != "" {
		t.Fatal(got)
	}
}

func TestManagePairedAddOfProgramNamesAndURLs(t *testing.T) {
	ctx := testCtx(t)
	m := newManaged(ctx, t)
	for _, raw := range []string{
		`{"name":"named","command":["a-tool-that-is-not-started"],"env":{"K":"fixture-secret"}}`,
		`{"name":"remote","url":"https://mcp.example/fixture-secret","headers":{"Authorization":"fixture-secret"}}`,
	} {
		data, err := m.mac.ManageAssistants(ctx, wire.ManageRequest{Action: wire.ManageAddIntegration, Definition: json.RawMessage(raw)})
		if err != nil || strings.Contains(string(data), "fixture-secret") || strings.Contains(string(data), "mcp.example") {
			t.Fatalf("add: %s %v", data, err)
		}
	}
	files := m.storedDefinitions()
	if len(files) != 2 {
		t.Fatalf("stored %v", files)
	}
	for _, file := range files {
		if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("copy = %v, %v", info, err)
		}
	}
	msg := m.refused(ctx, wire.ManageRequest{Action: wire.ManageAddIntegration, Definition: json.RawMessage(`{"name":"bad","url":"http://fixture-secret.example"}`)}, wire.CodeManageRefused)
	if strings.Contains(msg, "fixture-secret") || len(m.storedDefinitions()) != 2 {
		t.Fatalf("refusal %q, stored %v", msg, m.storedDefinitions())
	}
	for _, name := range []string{"named", "remote"} {
		manage[runtime.IntegrationsView](ctx, t, m.mac, wire.ManageRequest{Action: wire.ManageRemoveIntegration, Server: name})
	}
	if left := m.storedDefinitions(); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}
