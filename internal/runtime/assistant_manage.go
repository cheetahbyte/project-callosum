package runtime

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

// Assistant management for clients that hold stable IDs instead of names,
// such as one that shows several runtimes (ADR 0015). Nothing here starts work.

// ErrAssistantTextInvalid refuses instructions or memory that would not fit
// the assistant's files.
var ErrAssistantTextInvalid = history.ErrInvalid

// ErrAssistantMemoryChanged means another writer changed the notes.
var ErrAssistantMemoryChanged = history.ErrAssistantMemoryChanged

// SetAssistantMemory refuses stale edits, including clears.
func (rt *Runtime) SetAssistantMemory(ctx context.Context, id, text, revision string) error {
	store, err := rt.openStore(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	return store.SetAssistantMemory(ctx, id, text, revision)
}

// AssistantProfileView is a saved profile with the skills it can select.
type AssistantProfileView struct {
	AssistantProfile
	// Available are the usable skills of the user home.
	Available []string `json:"available"`
}

// ReadAssistantProfile is AssistantProfile as a client read view.
func (rt *Runtime) ReadAssistantProfile(ctx context.Context, id string) (AssistantProfileView, error) {
	p, err := rt.AssistantProfile(ctx, id)
	if err != nil {
		return AssistantProfileView{}, err
	}
	if p.Skills == nil {
		p.Skills = []string{}
	}
	view := AssistantProfileView{AssistantProfile: p, Available: []string{}}
	listed, _ := rt.Skills()
	for _, s := range listed {
		if s.Source == "user" && s.Unusable == "" {
			view.Available = append(view.Available, s.Name)
		}
	}
	return view, nil
}

// activeAssistantName resolves an ID. A name stays reserved for its
// assistant, so it still means the same one in a later call.
func (rt *Runtime) activeAssistantName(ctx context.Context, id string) (string, error) {
	active, err := rt.Assistants(ctx)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(active, func(a Assistant) bool { return a.ID == id })
	if i < 0 {
		return "", ErrAssistantNotFound
	}
	return active[i].Name, nil
}

// ReadAssistantByID is ReadAssistant of the active assistant with this ID.
func (rt *Runtime) ReadAssistantByID(ctx context.Context, id string) (AssistantDetailView, error) {
	name, err := rt.activeAssistantName(ctx, id)
	if err != nil {
		return AssistantDetailView{}, err
	}
	return rt.ReadAssistant(ctx, name)
}

// RemoveAssistantByID is RemoveAssistant of the active assistant with this ID.
func (rt *Runtime) RemoveAssistantByID(ctx context.Context, id string) (Assistant, error) {
	name, err := rt.activeAssistantName(ctx, id)
	if err != nil {
		return Assistant{}, err
	}
	return rt.RemoveAssistant(ctx, name)
}

// EndAssistantResponsibility is EndResponsibility for one of assistantID's
// own responsibilities; another's is ErrResponsibilityNotFound.
func (rt *Runtime) EndAssistantResponsibility(ctx context.Context, assistantID, responsibilityID string) (Responsibility, error) {
	v, err := rt.InspectAssistant(ctx, assistantID)
	if err != nil {
		return Responsibility{}, err
	}
	if !slices.ContainsFunc(v.Responsibilities, func(r ResponsibilityView) bool { return r.ID == responsibilityID }) {
		return Responsibility{}, ErrResponsibilityNotFound
	}
	return rt.EndResponsibility(ctx, responsibilityID)
}

// AssistantIntegrationManager uses the private chat tree when home hosts the
// assistants. Treating home as a project would reject the default data directory.
func (rt *Runtime) AssistantIntegrationManager() (*Runtime, error) {
	opt := rt.opt
	if opt.UserHome == "" || opt.Workspace != opt.UserHome {
		return rt, nil
	}
	if !filepath.IsAbs(opt.DataDir) {
		return nil, errIntegrationStorage
	}
	dir, err := integrationDataDir(opt.DataDir, nil)
	if err != nil {
		return nil, err
	}
	opt.Workspace = filepath.Join(dir, history.AssistantDir)
	if err = os.MkdirAll(opt.Workspace, 0o700); err != nil {
		return nil, errIntegrationStorage
	}
	info, err := os.Lstat(opt.Workspace)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return nil, errIntegrationStorage
	}
	return New(opt), nil
}

// managedDefinitions is the directory in the data directory that holds the
// definitions AddIntegrationDefinition received.
const managedDefinitions = "integrations"

var errDefinitionStorage = errors.New("could not store the MCP definition")

// AddIntegrationDefinition registers the MCP server that definition, the
// content of a definition file, describes. The runtime keeps a private copy,
// which Integrations deletes when the integration is removed. It starts nothing.
func (rt *Runtime) AddIntegrationDefinition(ctx context.Context, definition []byte) (IntegrationsView, error) {
	// Checks that the data directory is trusted before anything is written.
	if _, err := rt.Integrations(ctx, "list", "", ""); err != nil {
		return IntegrationsView{}, err
	}
	data, err := os.OpenRoot(rt.opt.DataDir)
	if err != nil {
		return IntegrationsView{}, errDefinitionStorage
	}
	defer func() { _ = data.Close() }()
	if err = data.Mkdir(managedDefinitions, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return IntegrationsView{}, errDefinitionStorage
	}
	name := filepath.Join(managedDefinitions, rand.Text()+".json")
	if err = writeNew(data, name, definition); err != nil {
		_ = data.Remove(name)
		return IntegrationsView{}, errDefinitionStorage
	}
	path := filepath.Join(rt.opt.DataDir, name)
	view, err := rt.Integrations(ctx, "add", path, "")
	if err != nil {
		// The registration may have been saved before the failure.
		read, cancel := rt.bounded(ctx)
		defer cancel()
		entries, _, readErr := rt.integrationEntries(read, "list", "", "")
		if readErr == nil && !slices.ContainsFunc(entries, func(e history.MCPIntegration) bool { return e.Path == path }) {
			_ = data.Remove(name)
		}
	}
	return view, err
}

func writeNew(dir *os.Root, name string, data []byte) error {
	f, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Sync(), f.Close())
}

// removeIntegration forgets a registration and deletes the definition if it
// is a copy the runtime made; a file the user registered stays.
func (rt *Runtime) removeIntegration(ctx context.Context, store *history.Store, name string) error {
	entries, err := store.MCPIntegrations(ctx)
	if err != nil {
		return err
	}
	if err = store.RemoveMCPIntegration(ctx, name); err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name == name && filepath.Dir(e.Path) == filepath.Join(rt.opt.DataDir, managedDefinitions) {
			if err = os.Remove(e.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return errors.New("the integration was removed, but its stored definition could not be deleted")
			}
		}
	}
	return nil
}
