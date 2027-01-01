package session

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

func TestSubmissionAcrossWriters(t *testing.T) {
	l, _ := newLog(t)
	r, id, err := l.ReserveSubmission("key")
	if r == nil || id != "" || err != nil {
		t.Fatal(id, err)
	}
	if _, _, err := l.ReserveSubmission("key"); !errors.Is(err, ErrSubmissionPending) {
		t.Fatal(err)
	}
	r.Cancel()
	next, _, err := l.ReserveSubmission("key")
	if err != nil {
		t.Fatal(err)
	}
	r.Cancel()
	id, off, err := next.Commit(userEntry("first"))
	if err != nil || id == "" {
		t.Fatal(id, err)
	}
	h, err := OpenHistory(l.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	page, _, err := h.From(off, h.End(), 1024)
	if err != nil || len(page) != 1 || off != page[0].Off || page[0].ID != id || page[0].IdempotencyKey != "key" || page[0].Message.Text() != "first" {
		t.Fatal(page, err)
	}
	for _, writer := range []*Log{l, reopen(t, l)} {
		r, got, err := writer.ReserveSubmission("key")
		if r != nil || got != id || err != nil || len(writer.Messages()) != 1 {
			t.Fatal(got, err)
		}
	}
}

func TestLegacyIDsAndTornKey(t *testing.T) {
	l, _ := newLog(t)
	appendAll(t, l, userEntry("keep existing ID"))
	existing := l.meta[0].id
	f, err := os.OpenFile(l.Path(), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := json.Marshal(userEntry("legacy"))
	if err != nil {
		t.Fatal(err)
	}
	torn := userEntry("uncommitted")
	torn.IdempotencyKey = "retry"
	line, err := json.Marshal(torn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString(strings.Repeat("x", replayChunk) + "\n" + string(legacy) + "\n" + string(legacy) + "\n" + string(line)); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	var first string
	for range 2 {
		l = reopen(t, l)
		if len(l.meta) != 3 || l.meta[0].id != existing || l.meta[1].id == "" || l.meta[1].id == l.meta[2].id || first != "" && first != l.meta[1].id {
			t.Fatal(l.meta)
		}
		first = l.meta[1].id
		h, err := OpenHistory(l.Path())
		if err != nil {
			t.Fatal(err)
		}
		page, _, err := h.Before(h.End(), 2*replayChunk)
		_ = h.Close()
		if err != nil || len(page) != 3 || page[1].ID != first || page[2].ID != l.meta[2].id {
			t.Fatal(page, err)
		}
	}
	r, id, err := l.ReserveSubmission("retry")
	if r == nil || id != "" || err != nil {
		t.Fatal(id, err)
	}
	if _, _, err = r.Commit(userEntry("retried")); err != nil {
		t.Fatal(err)
	}
	if got := reopen(t, l).Messages(); len(got) != 4 || got[3].Text() != "retried" {
		t.Fatal(got)
	}
}

func TestSubmissionRequiresBlobBeforeLogAppend(t *testing.T) {
	l, _ := newLog(t)
	e := userEntry("image")
	e.Message.Blocks = append(e.Message.Blocks, core.Block{Type: core.BlockImage, Blob: "missing"})
	r, _, err := l.ReserveSubmission("image")
	if err != nil {
		t.Fatal(err)
	}
	if id, _, err := r.Commit(e); err == nil || id != "" || l.Saved() {
		t.Fatal(id, err)
	}
	name, err := l.Blobs().Put([]byte("fixture"), "png")
	if err != nil {
		t.Fatal(err)
	}
	e.Message.Blocks[1].Blob = name
	r, _, err = l.ReserveSubmission("image")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = r.Commit(e); err != nil {
		t.Fatal(err)
	}
	next := reopen(t, l)
	data, err := next.Blobs().Get(next.Messages()[0].Blocks[1].Blob)
	if err != nil || string(data) != "fixture" {
		t.Fatal(err)
	}
}

func TestFailurePoisonsAppend(t *testing.T) {
	l, _ := newLog(t)
	// Publish the file first: a failure on an existing file leaves its tail uncertain.
	appendAll(t, l, Entry{Kind: KindCheck})
	end := l.End()
	failed := errors.New("sync failed")
	l.syncFile = func(*os.File) error { return failed }
	r, _, err := l.ReserveSubmission("lost")
	if err != nil {
		t.Fatal(err)
	}
	if id, _, err := r.Commit(userEntry("maybe")); id != "" || !errors.Is(err, failed) {
		t.Fatal(id, err)
	}
	if l.End() != end || len(l.Messages()) != 0 {
		t.Fatal("published failed append")
	}
	l.syncFile = (*os.File).Sync
	if err := l.Append(userEntry("next")); !errors.Is(err, failed) {
		t.Fatal(err)
	}
}

func TestRecoveryThroughContinuation(t *testing.T) {
	l, _ := newLog(t)
	appendAll(t, l, userEntry("hi"))
	if !reopen(t, l).Interrupted() {
		t.Fatal("missing interrupted prompt")
	}
	appendAll(t, l, assistantCalls("a", "b"), toolResult("a", "ok"))
	l = reopen(t, l)
	if !l.Interrupted() {
		t.Fatal("missing interrupted tool")
	}
	appendAll(t, l, Entry{Kind: KindMessage, Message: &core.Message{Role: core.RoleAssistant}})
	l = reopen(t, l)
	if l.Interrupted() || len(l.Messages()) != 5 || l.Messages()[3].CallID != "b" || !l.Messages()[3].IsError {
		t.Fatal(l.Messages())
	}
}
