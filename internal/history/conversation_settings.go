package history

import (
	"context"
	"database/sql"
	"errors"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
	"github.com/cheetahbyte/project-callosum/internal/requestid"
)

// RequestedWorkspace finds the checkout of an accepted request, for placement
// retries. Duplicate must still verify that the request's input matches.
func (s *Store) RequestedWorkspace(ctx context.Context, request string) (string, error) {
	rows, err := s.q.ClientRequest(ctx, nullString(requestid.Key(ctx, request)))
	if err != nil {
		return "", storageError("read request checkout", err)
	}
	if len(rows) == 0 {
		return "", nil
	}
	return rows[0].Workspace, nil
}

// ConversationMachine returns the resolved selector of a saved conversation.
// A blank selector represents history without an explicit machine pin.
func (s *Store) ConversationMachine(ctx context.Context, workspace, conversation string) (string, error) {
	id, err := s.resolve(ctx, workspace, conversation)
	if err != nil {
		return "", err
	}
	settings, err := readConversationSettings(ctx, s.q, id)
	if err != nil {
		return "", storageError("read conversation settings", err)
	}
	return settings.Machine, nil
}

func readConversationSettings(ctx context.Context, q *sqldb.Queries, id string) (sqldb.GetConversationSettingsRow, error) {
	row, err := q.GetConversationSettings(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return row, err
}

func checkSessionReceipt(ctx context.Context, q *sqldb.Queries, r sqldb.ClientRequestRow, o Options) (error, error) {
	if r.Seq == 1 {
		settings, err := readConversationSettings(ctx, q, r.ConversationID)
		if err != nil {
			return nil, err
		}
		if settings.Name != o.Name || settings.LaunchChoice != o.LaunchChoice {
			return reused(), nil
		}
	}
	selector, err := q.GetRunMachineChoice(ctx, r.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if selector != o.MachineChoice {
		return reused(), nil
	}
	return nil, nil
}

func saveConversationSettings(ctx context.Context, q *sqldb.Queries, p *Pending, isNew bool, o Options) error {
	if isNew && (o.Name != "" || o.Machine != "" || o.LaunchChoice != "") {
		if err := q.InsertConversationSettings(ctx, sqldb.InsertConversationSettingsParams{ConversationID: p.ID, Name: o.Name, Machine: o.Machine, LaunchChoice: o.LaunchChoice}); err != nil {
			return err
		}
	}
	if !isNew && o.CheckMachine {
		settings, err := readConversationSettings(ctx, q, p.ID)
		if err != nil {
			return err
		}
		if settings.Machine != o.PreviousMachine {
			return refuse(ErrConflict)
		}
		if o.Machine != settings.Machine {
			if err := q.SetConversationMachine(ctx, sqldb.SetConversationMachineParams{ConversationID: p.ID, Machine: o.Machine}); err != nil {
				return err
			}
		}
	}
	if o.MachineChoice != "" {
		return q.InsertRunMachineChoice(ctx, sqldb.InsertRunMachineChoiceParams{RunID: p.RunID, Selector: o.MachineChoice})
	}
	return nil
}

// ConversationPlacement reads the exact conversation's checkout and launch choice.
func (s *Store) ConversationPlacement(ctx context.Context, id string) (checkout, choice string, err error) {
	row, err := s.q.LatestConversationTarget(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", storageError("read conversation checkout", err)
	}
	settings, err := readConversationSettings(ctx, s.q, id)
	if err != nil {
		return "", "", storageError("read conversation settings", err)
	}
	return row.Workspace, settings.LaunchChoice, nil
}
