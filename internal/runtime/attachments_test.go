package runtime_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"
)

var pngBytes = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1}, 64)...)

func attachFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func images(req wire.Request) (out []soma.Block) {
	for _, m := range req.Messages {
		for _, b := range m.Blocks {
			if b.Type == soma.BlockImage {
				out = append(out, b)
			}
		}
	}
	return out
}

func TestAttachmentsAreSentKeptAndReplayed(t *testing.T) {
	rt, _, data := host(t, runtime.Seams{})
	gateway := newScripted(t, func(int, wire.Request) string { return answer("I see it") })
	shot, notes := attachFile(t, "screen shot.png", pngBytes), attachFile(t, "notes.txt", []byte("remember the milk"))
	var seen events
	if _, err := rt.Run(deadline(t), runtime.Request{Prompt: "what is this?", Model: gateway.model(), Attachments: []string{shot, notes}}, seen.observe); err != nil {
		t.Fatal(err)
	}
	id := seen.accepted(t).ConversationID

	view, err := rt.ReadConversation(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	files := view.Turns[0].Attachments
	if view.Turns[0].Prompt != "what is this?" || len(files) != 2 {
		t.Fatalf("turn = %+v, want the exact prompt and two attachments", view.Turns[0])
	}
	if f := files[0]; f.Name != "screen shot.png" || f.MIME != "image/png" || !f.Image || f.Size != int64(len(pngBytes)) {
		t.Errorf("image = %+v", f)
	}
	if f := files[1]; f.Name != "notes.txt" || f.MIME != "text/plain" || f.Image {
		t.Errorf("text file = %+v", f)
	}
	for _, f := range files {
		if !strings.HasPrefix(f.Path, data) {
			t.Errorf("%s is stored at %s, want it under the data directory", f.Name, f.Path)
		}
	}

	// The conversation must not depend on the originals.
	for _, p := range []string{shot, notes} {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	if kept, err := os.ReadFile(files[1].Path); err != nil || string(kept) != "remember the milk" {
		t.Errorf("kept file = %q, %v", kept, err)
	}
	if _, err := rt.Run(deadline(t), runtime.Request{Prompt: "and the corner?", Conversation: id, Model: gateway.model()}, nil); err != nil {
		t.Fatal(err)
	}
	reqs := gateway.requests()
	if len(reqs) != 2 {
		t.Fatalf("%d requests, want 2", len(reqs))
	}
	for i, req := range reqs {
		sent := images(req)
		if len(sent) != 1 || sent[0].MIME != "image/png" || sent[0].Blob != files[0].Path {
			t.Errorf("request %d images = %+v, want the stored image once", i, sent)
		}
		if !strings.Contains(allText(req), files[1].Path) {
			t.Errorf("request %d does not name the text file's path", i)
		}
	}
	if strings.Contains(allText(reqs[0]), "remember the milk") {
		t.Error("a text file's content was put in the prompt")
	}
}

func TestAttachmentsRefuseBeforeAnythingIsSaved(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := newScripted(t, func(int, wire.Request) string { return answer("no") })
	ok := attachFile(t, "ok.txt", []byte("x"))
	many := make([]string, 11)
	for i := range many {
		many[i] = ok
	}
	for name, req := range map[string]runtime.Request{
		"missing":       {Attachments: []string{ok, filepath.Join(t.TempDir(), "gone.txt")}},
		"directory":     {Attachments: []string{t.TempDir()}},
		"relative":      {Attachments: []string{"ok.txt"}},
		"empty":         {Attachments: []string{attachFile(t, "empty.txt", nil)}},
		"too large":     {Attachments: []string{attachFile(t, "big.bin", make([]byte, 20<<20+1))}},
		"too many":      {Attachments: many},
		"ephemeral":     {Attachments: []string{ok}, Ephemeral: true},
		"side question": {Attachments: []string{ok}, AskDuring: "run"},
	} {
		t.Run(name, func(t *testing.T) {
			req.Prompt, req.Model = "look", gateway.model()
			_, err := rt.Run(deadline(t), req, nil)
			if ie, isInput := errors.AsType[*inference.InputError](err); !isInput || ie.Field != "attachments" {
				t.Fatalf("err = %v, want an attachments InputError", err)
			}
		})
	}
	if n := len(gateway.requests()); n != 0 {
		t.Errorf("%d requests were sent", n)
	}
	if list, err := rt.Conversations(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("saved %d conversations, %v", len(list), err)
	}
}

func TestResendWithOtherAttachmentsIsNotTheSameRequest(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := newScripted(t, func(int, wire.Request) string { return answer("done") })
	first, other := attachFile(t, "a.txt", []byte("one")), attachFile(t, "a.txt", []byte("two"))
	send := func(path string) error {
		_, err := rt.Run(deadline(t), runtime.Request{Prompt: "look", RequestID: "same", Model: gateway.model(), Attachments: []string{path}}, nil)
		return err
	}
	if err := send(first); err != nil {
		t.Fatal(err)
	}
	if err := send(first); func() bool { _, dup := errors.AsType[*runtime.RefusalError](err); return !dup }() {
		t.Errorf("resend = %v, want a duplicate refusal", err)
	}
	if err := send(other); err == nil || strings.Contains(err.Error(), "already accepted as run") {
		t.Errorf("same ID with another file = %v, want a reused-ID refusal", err)
	}
	if n := len(gateway.requests()); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
}

func TestAssistantChatTakesAttachments(t *testing.T) {
	h := newSkillsHost(t)
	a := createAssistant(t, h.rt, "ada")
	opt := runtime.AgentRunOptions{Model: h.gateway.model(), Attachments: []string{attachFile(t, "shot.png", pngBytes)}}
	if _, err := h.rt.AssistantChat(deadline(t), a.ID, "what is this?", opt); err != nil {
		t.Fatal(err)
	}
	if reqs := h.gateway.requests(); len(reqs) != 1 || len(images(reqs[0])) != 1 {
		t.Fatalf("the image was not sent: %+v", reqs)
	}
	view, err := h.rt.ReadAssistantChat(t.Context(), a.ID)
	if err != nil || len(view.Turns) != 1 || len(view.Turns[0].Attachments) != 1 {
		t.Fatalf("chat = %+v, %v", view, err)
	}
}

func TestSavedChatAttachmentIsReadByItsTurnAndPosition(t *testing.T) {
	h := newSkillsHost(t)
	ada, bob := createAssistant(t, h.rt, "ada"), createAssistant(t, h.rt, "bob")
	if _, err := h.rt.ReadAssistantChatAttachment(t.Context(), ada.ID, "any", 0); !errors.Is(err, runtime.ErrAttachmentNotFound) {
		t.Errorf("unused chat = %v", err)
	}
	send := func(name, content string) string {
		result, err := h.rt.AssistantChat(deadline(t), ada.ID, "look", runtime.AgentRunOptions{Model: h.gateway.model(), Attachments: []string{attachFile(t, name, []byte(content))}})
		if err != nil {
			t.Fatal(err)
		}
		return result.RunID
	}
	first, second := send("a.txt", "one"), send("a.txt", "two")
	for run, want := range map[string]string{first: "one", second: "two"} {
		if data, err := h.rt.ReadAssistantChatAttachment(t.Context(), ada.ID, run, 0); err != nil || string(data) != want {
			t.Errorf("run %s = %q, %v; want %q", run, data, err, want)
		}
	}
	for name, err := range map[string]error{
		"past the end":      func() error { _, err := h.rt.ReadAssistantChatAttachment(t.Context(), ada.ID, first, 1); return err }(),
		"negative":          func() error { _, err := h.rt.ReadAssistantChatAttachment(t.Context(), ada.ID, first, -1); return err }(),
		"another assistant": func() error { _, err := h.rt.ReadAssistantChatAttachment(t.Context(), bob.ID, first, 0); return err }(),
	} {
		if !errors.Is(err, runtime.ErrAttachmentNotFound) {
			t.Errorf("%s = %v", name, err)
		}
	}
	if _, err := h.rt.RemoveAssistant(t.Context(), ada.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := h.rt.ReadAssistantChatAttachment(t.Context(), ada.ID, first, 0); !errors.Is(err, runtime.ErrAssistantArchived) {
		t.Errorf("removed assistant = %v", err)
	}
}
