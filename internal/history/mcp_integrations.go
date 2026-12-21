package history

import (
	"context"
	"database/sql"
	"errors"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// Registry errors distinguish name conflicts from stale selections.
var (
	ErrMCPIntegrationExists   = errors.New("an integration with that name already exists; remove it before replacing it")
	ErrMCPIntegrationNotFound = errors.New("no integration with that name is registered")
)

// MCPIntegration is only a reference and fingerprint, never the definition or its environment.
type MCPIntegration struct {
	Name, Path, SHA256 string
	AssistantIDs       []string
}

// MCPIntegrations lists registered definitions and active assistant assignments.
func (s *Store) MCPIntegrations(ctx context.Context) ([]MCPIntegration, error) {
	rows, err := s.q.ListMCPIntegrations(ctx)
	if err != nil {
		return nil, storageError("list integrations", err)
	}
	var out []MCPIntegration
	for _, row := range rows {
		if len(out) == 0 || out[len(out)-1].Name != row.Name {
			out = append(out, MCPIntegration{Name: row.Name, Path: row.DefinitionPath, SHA256: row.DefinitionSha256})
		}
		if row.AssistantID != "" {
			last := &out[len(out)-1]
			last.AssistantIDs = append(last.AssistantIDs, row.AssistantID)
		}
	}
	return out, nil
}

// AssignedMCPIntegrations returns definitions selected for an active assistant.
func (s *Store) AssignedMCPIntegrations(ctx context.Context, id string) ([]MCPIntegration, error) {
	if _, err := getActiveAssistant(ctx, s.q, id); err != nil {
		if r, ok := errors.AsType[*refusal](err); ok {
			return nil, r.err
		}
		return nil, storageError("check integration assistant", err)
	}
	rows, err := s.q.AssignedMCPIntegrations(ctx, id)
	if err != nil {
		return nil, storageError("read assigned integrations", err)
	}
	out := make([]MCPIntegration, 0, len(rows))
	for _, row := range rows {
		out = append(out, MCPIntegration{Name: row.Name, Path: row.DefinitionPath, SHA256: row.DefinitionSha256})
	}
	return out, nil
}

// AddMCPIntegration registers a definition without replacing an existing name.
func (s *Store) AddMCPIntegration(ctx context.Context, entry MCPIntegration) error {
	return s.writeTx(ctx, "add integration", func(q *sqldb.Queries, _ int64) error {
		n, err := q.InsertMCPIntegration(ctx, sqldb.InsertMCPIntegrationParams{
			Name: entry.Name, DefinitionPath: entry.Path, DefinitionSha256: entry.SHA256,
		})
		if err == nil && n == 0 {
			return refuse(ErrMCPIntegrationExists)
		}
		return err
	})
}

// RemoveMCPIntegration forgets the registration and its assignments, not the file.
func (s *Store) RemoveMCPIntegration(ctx context.Context, name string) error {
	return s.writeTx(ctx, "remove integration", func(q *sqldb.Queries, _ int64) error {
		n, err := q.DeleteMCPIntegration(ctx, name)
		if err == nil && n == 0 {
			return refuse(ErrMCPIntegrationNotFound)
		}
		return err
	})
}

// SetMCPAssignment checks the assistant and changes the assignment under the
// same writer transaction as assistant archival and integration removal.
func (s *Store) SetMCPAssignment(ctx context.Context, name, id string, assigned bool) error {
	return s.writeTx(ctx, "change integration assignment", func(q *sqldb.Queries, _ int64) error {
		if _, err := getActiveAssistant(ctx, q, id); err != nil {
			return err
		}
		if _, err := q.GetMCPIntegration(ctx, name); errors.Is(err, sql.ErrNoRows) {
			return refuse(ErrMCPIntegrationNotFound)
		} else if err != nil {
			return err
		}
		if assigned {
			return q.AssignMCPIntegration(ctx, sqldb.AssignMCPIntegrationParams{ServerName: name, AssistantID: id})
		}
		return q.UnassignMCPIntegration(ctx, sqldb.UnassignMCPIntegrationParams{ServerName: name, AssistantID: id})
	})
}
