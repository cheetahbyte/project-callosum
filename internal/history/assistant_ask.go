package history

import "context"

// ActiveAssistantResponsibilities lists the assistant's active responsibilities
// in workspace, without loading memory or work history.
func (s *Store) ActiveAssistantResponsibilities(ctx context.Context, workspace, assistantID string) ([]Responsibility, error) {
	rows, err := s.q.AssistantResponsibilities(ctx, assistantID)
	if err != nil {
		return nil, storageError("read responsibilities", err)
	}
	var active []Responsibility
	for _, row := range rows {
		if row.Workspace == workspace && !row.EndedAt.Valid {
			active = append(active, responsibilityOf(row))
		}
	}
	return active, nil
}
