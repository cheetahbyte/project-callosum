package history

import (
	_ "embed"
	"errors"
	"fmt"
	"testing"
)

func TestWorkspaceUpgradePreservesCommittedQueue(t *testing.T) {
	for _, version := range []int{35, 36, 37} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			dir := t.TempDir()
			s, err := openWith(t.Context(), dir, migrations[:version])
			must(t, err)
			a := turn(t, s, bind("/ws"), "", "task", "answer", "completed")
			closeStore(t, s)
			enqueueBeforeSettings(t, dir, a, "later")
			s = open(t, dir)
			wantQueue(t, s, "/ws", a.ID, "later=queued")
			closeStore(t, s)
			if schemaText(t, dir) != freshSchema(t) {
				t.Fatal("wrong upgraded schema")
			}
		})
	}
}

func enqueueBeforeSettings(t *testing.T, dir string, after *Pending, message string) {
	t.Helper()
	execClosed(t, dir, stmt{`INSERT INTO queued_messages (id, conversation_id, request_id, after_run_id, submitted, content, state, created_at, updated_at)
		VALUES ('queued-id', ?, 'queued-request', ?, ?, ?, 'queued', 1, 1)`, []any{after.ID, after.RunID, message, message}})
}

//go:embed testdata/workspace-preview/0037_workspace_cleanup.sql
var previewCleanupSQL string

//go:embed testdata/workspace-preview/0038_queued_messages.sql
var previewQueueSQL string

func previewStore(t *testing.T, version int) string {
	t.Helper()
	dir := t.TempDir()
	legacy := append([]string{}, migrations[:34]...)
	legacy = append(legacy, migrations[36], migrations[37], previewCleanupSQL, previewQueueSQL)
	s, err := openWith(t.Context(), dir, legacy[:version])
	must(t, err)
	a := turn(t, s, bind("/ws"), "", "test", "saved", "completed")
	if version >= 37 {
		recordCheckout(t, s, cleanupPath)
	}
	closeStore(t, s)
	if version >= 38 {
		enqueueBeforeSettings(t, dir, a, "queued")
	}
	execClosed(t, dir, stmt{`INSERT INTO feedback VALUES(1,'id',1,'agent','blocked','','','/ws',?,?,?,'','')`, []any{a.ID, a.RunID, a.RunID}})
	if version >= 36 {
		execClosed(t, dir, stmt{`INSERT INTO assistant_events VALUES('id','/ws','ci','push','','key','','done',1)`, nil})
	}
	return dir
}

func TestWorkspaceUpgradeFromPreview(t *testing.T) {
	want := freshSchema(t)
	for _, v := range []int{35, 36, 37, 38} {
		t.Run(fmt.Sprint(v), func(t *testing.T) {
			dir := previewStore(t, v)
			dump := columnDump(t, dir, tableNames(t, rawDB(t, dir))...)
			before := dump()
			for range 2 {
				closeStore(t, open(t, dir))
			}
			if rawVersion(t, dir) != latestVersion || schemaText(t, dir) != want || dump() != before {
				t.Fatal("wrong version, schema or saved data after reopening")
			}
		})
	}
}

func TestWorkspaceUpgradeRejectsUnknownPreview(t *testing.T) {
	dir := previewStore(t, 36)
	execClosed(t, dir, stmt{"DROP INDEX assistant_event_rules_by_workspace", nil})
	before := schemaText(t, dir)
	s, err := Open(t.Context(), dir)
	if s != nil {
		closeStore(t, s)
	}
	if !errors.Is(err, ErrDiverged) || schemaText(t, dir) != before || rawVersion(t, dir) != 36 {
		t.Fatalf("unexpected result or modified database: %v", err)
	}
}
