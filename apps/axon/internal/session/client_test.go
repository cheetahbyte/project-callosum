package session

import (
	"encoding/json"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

func commit(t *testing.T, l *Log, key string, e Entry) string {
	t.Helper()
	r, existing, err := l.ReserveSubmission(key)
	if err != nil {
		t.Fatal(err)
	}
	if r == nil {
		return existing
	}
	id, _, err := r.Commit(e)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestClientEntryProjectsAndDeduplicates(t *testing.T) {
	l, _ := newLog(t)
	appendAll(t, l, userEntry("hi"), Entry{Kind: KindMessage, Message: &core.Message{Role: core.RoleAssistant}})
	blob, err := l.Blobs().Put([]byte("png"), "png")
	if err != nil {
		t.Fatal(err)
	}
	e := Entry{
		Kind: KindClient, ClientKind: "job_report", Data: json.RawMessage(`{"job":7}`),
		Message: &core.Message{Role: core.RoleUser, Blocks: []core.Block{
			{Type: core.BlockText, Text: "job 7 done"}, {Type: core.BlockImage, Blob: blob},
		}},
	}
	id := commit(t, l, "job-7", e)
	// History only: no model content, no context message.
	commit(t, l, "", Entry{Kind: KindClient, ClientKind: "call_event", Data: json.RawMessage(`[1]`)})

	for _, lg := range []*Log{l, reopen(t, l)} {
		msgs := lg.Messages()
		if len(msgs) != 3 || msgs[2].Text() != "job 7 done" || msgs[2].Blocks[1].Blob != blob || !lg.Injected(2) || lg.EntryID(2) != id {
			t.Fatal(msgs)
		}
		if lg.Interrupted() {
			t.Fatal("idle append reported as interrupted run")
		}
		if r, got, err := lg.ReserveSubmission("job-7"); r != nil || got != id || err != nil {
			t.Fatal(got, err)
		}
	}
	h, err := OpenHistory(l.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	page, _, err := h.Before(h.End(), 1<<20)
	if err != nil || len(page) != 4 {
		t.Fatal(page, err)
	}
	got := page[2]
	if got.Kind != KindClient || got.ID != id || got.ClientKind != "job_report" || string(got.Data) != `{"job":7}` || !PageBoundary(&got.Entry) {
		t.Fatal(got)
	}
	if page[3].ClientKind != "call_event" || string(page[3].Data) != `[1]` || page[3].Message != nil {
		t.Fatal(page[3])
	}
}

func TestSubmissionMetadataSurvivesReopen(t *testing.T) {
	l, _ := newLog(t)
	e := userEntry("hello")
	e.Metadata = json.RawMessage(`{"from":"slack","files":["a"],"request":"r1"}`)
	id := commit(t, l, "p", e)
	h, err := OpenHistory(reopen(t, l).Path())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	page, _, err := h.Before(h.End(), 1<<20)
	if err != nil || len(page) != 1 || page[0].ID != id || string(page[0].Metadata) != string(e.Metadata) {
		t.Fatal(page, err)
	}
}

func TestClientEntryRejected(t *testing.T) {
	l, _ := newLog(t)
	for _, e := range []Entry{
		{Kind: KindClient},
		{Kind: KindClient, ClientKind: "x", Message: &core.Message{Role: core.RoleAssistant}},
		{Kind: KindClient, ClientKind: "x", Data: json.RawMessage(`{`)},
		{Kind: KindCheck},
	} {
		r, _, err := l.ReserveSubmission("k")
		if err != nil {
			t.Fatal(err)
		}
		if id, _, err := r.Commit(e); err == nil || id != "" {
			t.Fatal(e, id)
		}
	}
	// Each failure released the key without writing.
	if l.Saved() {
		t.Fatal("rejected entry written")
	}
	commit(t, l, "k", Entry{Kind: KindClient, ClientKind: "x"})
}

func TestCompactionKeepsClientEntry(t *testing.T) {
	l, _ := newLog(t)
	appendAll(t, l, userEntry("old"), Entry{Kind: KindMessage, Message: &core.Message{Role: core.RoleAssistant}})
	id := commit(t, l, "c", Entry{Kind: KindClient, ClientKind: "bot", Message: &core.Message{
		Role: core.RoleUser, Blocks: []core.Block{{Type: core.BlockText, Text: "from bot"}},
	}})
	appendAll(t, l, Entry{Kind: KindCompaction, Summary: "s", FirstKept: id})
	for _, lg := range []*Log{l, reopen(t, l)} {
		msgs := lg.Messages()
		if len(msgs) != 2 || msgs[1].Text() != "from bot" || lg.EntryID(1) != id {
			t.Fatal(msgs)
		}
	}
}

func TestExplicitNullSurvives(t *testing.T) {
	l, _ := newLog(t)
	commit(t, l, "", Entry{Kind: KindClient, ClientKind: "x", Data: json.RawMessage(`null`)})
	e := userEntry("hi")
	e.Metadata = json.RawMessage(`null`)
	commit(t, l, "", e)
	commit(t, l, "", Entry{Kind: KindClient, ClientKind: "absent"})
	h, err := OpenHistory(reopen(t, l).Path())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	page, _, err := h.Before(h.End(), 1<<20)
	if err != nil || len(page) != 3 || string(page[0].Data) != "null" || string(page[1].Metadata) != "null" || page[2].Data != nil {
		t.Fatal(page, err)
	}
}
