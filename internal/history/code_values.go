package history

import (
	"context"
	"database/sql"
	"errors"
)

// StoreCodeValue writes a JSON value, returning false if a new key would exceed maxKeys.
func (p *Pending) StoreCodeValue(ctx context.Context, key, value string, maxKeys int) (bool, error) {
	var stored bool
	err := p.s.eventTx(ctx, "store code value", func(tx *sql.Tx, _ int64) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO code_values (conversation_id, key, value)
   SELECT ?, ?, ? WHERE EXISTS (SELECT 1 FROM code_values WHERE conversation_id = ? AND key = ?)
   OR (SELECT count(*) FROM code_values WHERE conversation_id = ?) < ?
   ON CONFLICT (conversation_id, key) DO UPDATE SET value = excluded.value`, p.ID, key, value, p.ID, key, p.ID, maxKeys)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		stored = n == 1
		return err
	})
	return stored, err
}

// LoadCodeValue reads a conversation value or returns JSON null for a missing key.
func (p *Pending) LoadCodeValue(ctx context.Context, key string) (string, error) {
	if err := p.s.poisoned(); err != nil {
		return "", err
	}
	var value string
	err := p.s.db.QueryRowContext(ctx, `SELECT value FROM code_values WHERE conversation_id = ? AND key = ?`, p.ID, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "null", nil
	}
	return value, err
}
