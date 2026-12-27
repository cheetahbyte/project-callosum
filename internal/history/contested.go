package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Three development branches each shipped a different migration as schema
// version 8 (spec 0034). The shared sequence keeps all three, as versions
// contestedVersion to sharedVersion, so a store at contestedVersion holds
// exactly one of them. Which one is read from the schema, never assumed.
const (
	contestedVersion = 8
	sharedVersion    = 10
)

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// schemaOf renders every schema object of a database, including its exact
// SQL text, in a stable order.
func schemaOf(ctx context.Context, q querier) (string, error) {
	rows, err := q.QueryContext(ctx, "SELECT type, name, tbl_name, coalesce(sql, '') FROM sqlite_schema ORDER BY type, name")
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }() // read-only; Err reports failures
	var b strings.Builder
	for rows.Next() {
		var typ, name, table, text string
		if err := rows.Scan(&typ, &name, &table, &text); err != nil {
			return "", err
		}
		b.WriteString(typ + "\x00" + name + "\x00" + table + "\x00" + text + "\x00\n")
	}
	return b.String(), rows.Err()
}

// schemaAfter returns the schema of a new in-memory database after stmts.
func schemaAfter(ctx context.Context, stmts []string) (string, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return "", err
	}
	defer func() { _ = db.Close() }() // in memory; nothing to lose
	// One connection: every connection to :memory: is its own database.
	conn, err := db.Conn(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close() }()
	for _, s := range stmts {
		if _, err := conn.ExecContext(ctx, s); err != nil {
			return "", err
		}
	}
	return schemaOf(ctx, conn)
}

// contestedMigration returns the index in migs of the one migration that a
// store at contestedVersion holds on top of the earlier ones. A schema that
// matches none of them exactly is refused with ErrDiverged.
func contestedMigration(ctx context.Context, conn *sql.Conn, migs []string) (int, error) {
	have, err := schemaOf(ctx, conn)
	if err != nil {
		return 0, storageError("read schema", err)
	}
	base := migs[:contestedVersion-1]
	for i := contestedVersion - 1; i < sharedVersion; i++ {
		want, err := schemaAfter(ctx, append(slices.Clone(base), migs[i]))
		if err != nil {
			return 0, storageError("read schema", err)
		}
		if have == want {
			return i, nil
		}
	}
	return 0, fmt.Errorf("history: schema version %d: %w", contestedVersion, ErrDiverged)
}

// reconcile brings a store that holds migs[held] as contestedVersion to
// sharedVersion in one transaction: it applies the other contested
// migrations, which only add schema, and commits only if the result is
// exactly the schema a fresh store has at sharedVersion. No row is touched.
func reconcile(ctx context.Context, conn *sql.Conn, migs []string, held int) error {
	var missing []string
	for i := contestedVersion - 1; i < sharedVersion; i++ {
		if i != held {
			missing = append(missing, migs[i])
		}
	}
	return completeSchema(ctx, conn, contestedVersion, migs[:sharedVersion], missing)
}

// The preview shipped feedback, events and cleanup before the message queue.
// Both orders produce the same schema at 38. Only 35–37 need disambiguation.
const workspaceSharedVersion = 38

func reconcileWorkspacePreview(ctx context.Context, conn *sql.Conn, migs []string, version int) (int, error) {
	if version < 35 || version >= workspaceSharedVersion || len(migs) < workspaceSharedVersion {
		return version, nil
	}
	have, err := schemaOf(ctx, conn)
	if err != nil {
		return version, storageError("read schema", err)
	}
	normal, err := schemaAfter(ctx, migs[:version])
	if err != nil {
		return version, storageError("read schema", err)
	}
	if have == normal {
		return version, nil
	}
	queue, cleanup, feedback, events := migs[34], migs[35], migs[36], migs[37]
	legacy := append(slices.Clone(migs[:34]), feedback)
	missing := []string{queue, cleanup}
	if version == 35 {
		missing = append(missing, events)
	} else {
		legacy = append(legacy, events)
	}
	if version == 37 {
		// The preview added this trigger with the queue, not the cleanup tables.
		const marker = "CREATE TRIGGER queued_messages_workspace_retired"
		before, after, ok := strings.Cut(cleanup, marker)
		if !ok {
			return version, ErrDiverged
		}
		legacy = append(legacy, before)
		missing = []string{queue, marker + after}
	}
	preview, err := schemaAfter(ctx, legacy)
	if err != nil {
		return version, storageError("read schema", err)
	}
	if have != preview {
		return version, fmt.Errorf("history: schema version %d: %w", version, ErrDiverged)
	}
	return workspaceSharedVersion, completeSchema(ctx, conn, version, migs[:workspaceSharedVersion], missing)
}

func completeSchema(ctx context.Context, conn *sql.Conn, from int, target, missing []string) error {
	want, err := schemaAfter(ctx, target)
	if err != nil {
		return storageError("read schema", err)
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return storageError("reconcile schema", err)
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	var version int
	if err = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return storageError("reconcile schema", err)
	}
	if version != from {
		return storageError("reconcile schema", errors.New("schema changed concurrently"))
	}
	for _, stmt := range missing {
		if _, err = tx.ExecContext(ctx, stmt); err != nil {
			return storageError("reconcile schema", err)
		}
	}
	got, err := schemaOf(ctx, tx)
	if err != nil {
		return storageError("reconcile schema", err)
	}
	if got != want {
		return fmt.Errorf("history: schema version %d: %w", from, ErrDiverged)
	}
	if _, err = tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d; PRAGMA application_id = %d", len(target), appID)); err != nil {
		return storageError("reconcile schema", err)
	}
	if err = tx.Commit(); err != nil {
		return storageError("reconcile schema", err)
	}
	return nil
}
