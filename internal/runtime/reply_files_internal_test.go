package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/history"
)

type replyFixture struct {
	rt      *Runtime
	store   *history.Store
	binding history.Binding
	data    string
}

func newReplyFixture(t *testing.T) *replyFixture {
	t.Helper()
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &replyFixture{
		data:    t.TempDir(),
		binding: history.Binding{Workspace: workspace, Endpoint: "http://127.0.0.1", Upstream: "scripted", Model: "m"},
	}
	f.rt = New(Options{DataDir: f.data, Workspace: workspace})
	if f.store, err = f.rt.openStore(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.store.Close() })
	return f
}

func (f *replyFixture) begin(t *testing.T, conversation, request string, tools bool) *history.Pending {
	t.Helper()
	p, err := f.store.Begin(t.Context(), f.binding, conversation, "make a file", history.Options{Tools: tools, ClientRequest: request})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func finish(t *testing.T, p *history.Pending) {
	t.Helper()
	if err := p.Finish(t.Context(), "attached", "completed"); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
}

func newItem(t *testing.T, name string, data []byte) attachment.Item {
	t.Helper()
	item, err := attachment.NewItem(name, data)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

func (f *replyFixture) save(t *testing.T, run, name string, data []byte) attachment.Item {
	t.Helper()
	item := newItem(t, name, data)
	if err := f.rt.saveReplyFile(t.Context(), f.store, run, item); err != nil {
		t.Fatal(err)
	}
	return item
}

func TestReplyFilesSurviveReopeningAndStaySeparateFromInputs(t *testing.T) {
	f := newReplyFixture(t)
	png := append([]byte("\x89PNG\r\n\x1a\n"), 0, 1, 2)
	p := f.begin(t, "", "first", true)
	f.save(t, p.RunID, "shot.png", png)
	f.save(t, p.RunID, "report.pdf", []byte("%PDF-1.7 report"))
	finish(t, p)

	next := f.begin(t, p.ID, "second", true)
	if len(next.Prior) != 1 || len(next.Prior[0].Attachments) != 0 {
		t.Errorf("prior turn = %+v, want no input files", next.Prior)
	}
	finish(t, next)
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}

	reopened := New(Options{DataDir: f.data, Workspace: f.binding.Workspace})
	view, err := reopened.ReadConversation(t.Context(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	turn := view.Turns[0]
	want := []AttachmentItem{
		{Name: "shot.png", MIME: "image/png", Size: int64(len(png)), Image: true},
		{Name: "report.pdf", MIME: "application/pdf", Size: 15},
	}
	if fmt.Sprint(turn.Outputs) != fmt.Sprint(want) || len(turn.Attachments) != 0 || len(view.Turns[1].Outputs) != 0 {
		t.Errorf("turns = %+v, want outputs %+v on the first only", view.Turns, want)
	}
	encoded, err := json.Marshal(turn)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), `"path"`) || strings.Contains(string(encoded), f.data) {
		t.Errorf("a path is disclosed: %s", encoded)
	}
	for i, content := range [][]byte{png, []byte("%PDF-1.7 report")} {
		if data, err := reopened.ReadReplyFile(t.Context(), p.ID, p.RunID, i); err != nil || !bytes.Equal(data, content) {
			t.Errorf("file %d = %q, %v", i, data, err)
		}
	}
}

func TestReplyFileIsReadOnlyByItsExactConversationRunAndPosition(t *testing.T) {
	f := newReplyFixture(t)
	a, b := f.begin(t, "", "a", true), f.begin(t, "", "b", true)
	f.save(t, a.RunID, "a.txt", []byte("a"))
	f.save(t, b.RunID, "b.txt", []byte("b"))
	for name, c := range map[string]struct {
		conversation, run string
		index             int
	}{
		"other conversation":  {b.ID, a.RunID, 0},
		"other run":           {a.ID, b.RunID, 0},
		"conversation prefix": {a.ID[:8], a.RunID, 0},
		"run prefix":          {a.ID, a.RunID[:8], 0},
		"past the end":        {a.ID, a.RunID, 1},
		"negative":            {a.ID, a.RunID, -1},
	} {
		if data, err := f.rt.ReadReplyFile(t.Context(), c.conversation, c.run, c.index); !errors.Is(err, ErrReplyFileNotFound) || data != nil {
			t.Errorf("%s = %q, %v", name, data, err)
		}
	}
}

func TestChangedOrMissingReplyFileIsRefused(t *testing.T) {
	f := newReplyFixture(t)
	p := f.begin(t, "", "a", true)
	path := f.save(t, p.RunID, "a.txt", []byte("right")).Path(f.data)
	if err := os.WriteFile(path, []byte("wrong"), 0o600); err != nil {
		t.Fatal(err)
	}
	if data, err := f.rt.ReadReplyFile(t.Context(), p.ID, p.RunID, 0); !errors.Is(err, ErrReplyFileNotFound) || data != nil {
		t.Errorf("changed = %q, %v", data, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if data, err := f.rt.ReadReplyFile(t.Context(), p.ID, p.RunID, 0); !errors.Is(err, ErrReplyFileNotFound) || data != nil {
		t.Errorf("missing = %q, %v", data, err)
	}
}

func TestRefusedReplyFileStoresNothingAndTheRunContinues(t *testing.T) {
	f := newReplyFixture(t)
	full, text, ended := f.begin(t, "", "full", true), f.begin(t, "", "text", false), f.begin(t, "", "ended", true)
	for i := range attachment.MaxFiles {
		f.save(t, full.RunID, fmt.Sprintf("%d.txt", i), []byte{byte('a' + i)})
	}
	finish(t, ended)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	open := f.begin(t, "", "open", true)
	extra := newItem(t, "extra.txt", []byte("extra"))
	for name, c := range map[string]struct {
		ctx  context.Context
		run  string
		item attachment.Item
	}{
		"eleventh file": {t.Context(), full.RunID, extra},
		"text-only run": {t.Context(), text.RunID, extra},
		"finished run":  {t.Context(), ended.RunID, extra},
		"unknown run":   {t.Context(), "missing", extra},
		"empty item":    {t.Context(), open.RunID, attachment.Item{}},
		"cancelled":     {cancelled, open.RunID, extra},
	} {
		if err := f.rt.saveReplyFile(c.ctx, f.store, c.run, c.item); err == nil {
			t.Errorf("%s was saved", name)
		}
	}
	if _, err := os.Stat(extra.Path(f.data)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("refused content was stored: %v", err)
	}
	view, err := f.rt.ReadConversation(t.Context(), full.ID)
	if err != nil || len(view.Turns[0].Outputs) != attachment.MaxFiles {
		t.Errorf("full run = %+v, %v", view, err)
	}
	f.save(t, open.RunID, "later.txt", []byte("later"))
	finish(t, open)
}

func TestCancelledReplyFileReadReturnsNoContent(t *testing.T) {
	f := newReplyFixture(t)
	p := f.begin(t, "", "a", true)
	f.save(t, p.RunID, "a.txt", []byte("a"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if data, err := f.rt.ReadReplyFile(ctx, p.ID, p.RunID, 0); !errors.Is(err, context.Canceled) || data != nil {
		t.Errorf("read = %q, %v", data, err)
	}
}
