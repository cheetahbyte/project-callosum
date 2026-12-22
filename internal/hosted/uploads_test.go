//go:build darwin || linux

package hosted_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/remote"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

var shot = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{7}, 300<<10)...)

// picked reads files, given as names each followed by its content, a user of the client's machine chose, then removes the
// originals: nothing after this may depend on them.
func picked(t *testing.T, files ...string) []attachment.Item {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for pair := range slices.Chunk(files, 2) {
		path := filepath.Join(dir, pair[0])
		if err := os.WriteFile(path, []byte(pair[1]), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	items, err := attachment.Read(paths)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	return items
}

func answering(t *testing.T, n int) func(int, *somaSession) {
	t.Helper()
	return func(i int, s *somaSession) {
		if i >= n {
			t.Errorf("unexpected model request %d", i)
			return
		}
		s.start()
		s.answer("Seen.")
	}
}

// noSpool points uploads in progress at a directory and checks that none is
// left there.
func noSpool(t *testing.T) func() {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	return func() {
		t.Helper()
		if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
			t.Errorf("uploads left behind: %v, %v", left, err)
		}
	}
}

func TestPairedUploadIsKeptRetriedAndRetrieved(t *testing.T) {
	ctx := testCtx(t)
	cleaned := noSpool(t)
	e := newDurableEnv(t, answering(t, 1))
	h := e.servePersonal()
	ada, bob := createHosted(ctx, t, h.rt, "ada"), createHosted(ctx, t, h.rt, "bob")
	device := e.pairDevice(ctx, "mac")
	mac := remoteClient(t, h.base, device)
	const name = `über "shot" 100%.png`
	files := picked(t, name, string(shot), "notes.txt", "remember the milk")
	message := wire.AssistantChatRequest{RequestID: "one", Prompt: "What is this?"}

	sent, err := mac.SendAssistantChat(ctx, ada.ID, message, files...)
	if err != nil || sent.Duplicate {
		t.Fatalf("send = %s, %v", dump(sent), err)
	}
	run := sent.Run.RunID
	endHostedTurn(ctx, t, mac, run, "Seen.")

	check := func(when string, c *client.Client) {
		t.Helper()
		again, sendErr := c.SendAssistantChat(ctx, ada.ID, message, files...)
		if sendErr != nil || !again.Duplicate || again.Run.RunID != run {
			t.Errorf("%s: resend = %s, %v; want run %s", when, dump(again), sendErr, run)
		}
		for what, other := range map[string][]attachment.Item{
			"no files":        nil,
			"other content":   picked(t, name, string(shot), "notes.txt", "remember the tea!"),
			"another name":    picked(t, name, string(shot), "todo.txt", "remember the milk"),
			"another order":   {files[1], files[0]},
			"one file fewer":  files[:1],
			"a repeated file": {files[0], files[1], files[1]},
		} {
			_, sendErr = c.SendAssistantChat(ctx, ada.ID, message, other...)
			wantCode(t, when+": "+what, sendErr, wire.CodeRequestConflict)
		}
		view := readChat(ctx, t, c, ada.ID)
		if len(view.Turns) != 1 || len(view.Turns[0].Attachments) != 2 {
			t.Fatalf("%s: chat = %s", when, dump(view))
		}
		first, second := view.Turns[0].Attachments[0], view.Turns[0].Attachments[1]
		if first.Name != name || first.MIME != "image/png" || !first.Image || first.Size != int64(len(shot)) || second.Name != "notes.txt" || second.MIME != "text/plain" {
			t.Errorf("%s: saved files = %s", when, dump(view.Turns[0].Attachments))
		}
		if first.Path != "" || second.Path != "" {
			t.Errorf("%s: a paired client was told host paths", when)
		}
		for i, want := range []string{string(shot), "remember the milk"} {
			got, readErr := c.AssistantAttachment(ctx, ada.ID, run, i)
			if readErr != nil || string(got) != want {
				t.Errorf("%s: file %d = %d bytes, %v", when, i, len(got), readErr)
			}
		}
	}
	check("same host", mac)

	for what, target := range map[string]struct {
		assistant, run string
		index          int
	}{
		"another assistant": {bob.ID, run, 0},
		"another turn":      {ada.ID, strings.Repeat("0", len(run)), 0},
		"a prefix":          {ada.ID, run[:8], 0},
		"a path":            {ada.ID, "../../" + run, 0},
		"past the end":      {ada.ID, run, 2},
		"negative":          {ada.ID, run, -1},
	} {
		if data, readErr := mac.AssistantAttachment(ctx, target.assistant, target.run, target.index); readErr == nil || data != nil {
			t.Errorf("%s returned %d bytes, %v", what, len(data), readErr)
		}
	}
	_, err = mac.AssistantAttachment(ctx, strings.Repeat("0", 32), run, 0)
	wantCode(t, "unknown assistant", err, wire.CodeUnknownAssistant)

	if err = h.stop(); err != nil {
		t.Fatal(err)
	}
	h = e.servePersonal()
	check("after restart", remoteClient(t, h.base, device))
	e.wantModelRequests(1)
	cleaned()
}

func TestSavedAttachmentIsServedOnlyIntact(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, answering(t, 1))
	h := e.servePersonal()
	ada := createHosted(ctx, t, h.rt, "ada")
	mac := remoteClient(t, h.base, e.pairDevice(ctx, "mac"))
	sent, err := mac.SendAssistantChat(ctx, ada.ID, wire.AssistantChatRequest{RequestID: "one", Prompt: "Look"}, picked(t, "a.txt", "original")...)
	if err != nil {
		t.Fatal(err)
	}
	endHostedTurn(ctx, t, mac, sent.Run.RunID, "Seen.")
	local, err := h.rt.ReadAssistantChat(ctx, ada.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored := local.Turns[0].Attachments[0].Path
	secret := filepath.Join(t.TempDir(), "secret")
	if err = os.WriteFile(secret, []byte("password"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, change := range []struct {
		name string
		do   func() error
	}{
		{"changed", func() error { return os.WriteFile(stored, []byte("tampered"), 0o600) }},
		{"replaced by a link", func() error { return errors.Join(os.Remove(stored), os.Symlink(secret, stored)) }},
		{"missing", func() error { return os.Remove(stored) }},
	} {
		if err = change.do(); err != nil {
			t.Fatal(err)
		}
		data, readErr := mac.AssistantAttachment(ctx, ada.ID, sent.Run.RunID, 0)
		wantCode(t, change.name, readErr, wire.CodeUnknownAttachment)
		if data != nil {
			t.Errorf("%s: returned %q", change.name, data)
		}
	}
}

// part is one part of a handmade upload.
type part struct{ field, name, body string }

func postParts(ctx context.Context, t *testing.T, base string, e remote.Enrollment, assistant string, parts []part, cut bool) (int, string) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for _, p := range parts {
		header := textproto.MIMEHeader{}
		disposition := `form-data; name="` + p.field + `"`
		if p.name != "" {
			disposition += `; filename="` + p.name + `"`
		}
		header.Set("Content-Disposition", disposition)
		w, err := form.CreatePart(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(w, p.body); err != nil {
			t.Fatal(err)
		}
	}
	if !cut {
		if err := form.Close(); err != nil {
			t.Fatal(err)
		}
	}
	hc, err := e.HTTPClient()
	if err != nil {
		t.Fatal(err)
	}
	defer hc.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/assistants/"+assistant+"/chat", &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	reply, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(reply)
}

func TestRefusedUploadsStartAndKeepNothing(t *testing.T) {
	ctx := testCtx(t)
	cleaned := noSpool(t)
	e := newDurableEnv(t, answering(t, 0))
	h := e.servePersonal()
	ada := createHosted(ctx, t, h.rt, "ada")
	device := e.pairDevice(ctx, "mac")
	request := part{"request", "", `{"request_id":"one","prompt":"Look"}`}
	file := part{"file", "a.txt", "a"}
	eleven := []part{request}
	for range 11 {
		eleven = append(eleven, file)
	}
	for name, tc := range map[string]struct {
		parts []part
		cut   bool
		want  string
	}{
		"no request":      {parts: []part{file}, want: "request"},
		"path in request": {parts: []part{{"request", "", `{"request_id":"one","prompt":"Look","attachments":["/etc/hosts"]}`}, file}, want: "not a valid"},
		"empty message":   {parts: []part{{"request", "", `{"request_id":"one","prompt":" "}`}, file}, want: "prompt"},
		"large request":   {parts: []part{{"request", "", `{"prompt":"` + strings.Repeat("x", 1<<20) + `"}`}, file}, want: "1 MiB"},
		"unknown part":    {parts: []part{request, {"path", "", "/etc/hosts"}}, want: "not a valid"},
		"no files":        {parts: []part{request}, want: "file"},
		"empty file":      {parts: []part{request, {"file", "empty.txt", ""}}, want: "the file is empty"},
		"large file":      {parts: []part{request, {"file", "big.bin", strings.Repeat("x", attachment.MaxBytes+1)}}, want: "larger than 20 MB"},
		"too many files":  {parts: eleven, want: "at most 10"},
		"cut off":         {parts: []part{request, file}, cut: true, want: "not a valid"},
		"good then empty": {parts: []part{request, file, {"file", "empty.txt", ""}}, want: "empty.txt"},
		"dot name":        {parts: []part{request, {"file", "..", ""}}, want: "the file is empty"},
	} {
		status, reply := postParts(ctx, t, h.base, device, ada.ID, tc.parts, tc.cut)
		if status != http.StatusBadRequest || !strings.Contains(reply, tc.want) || strings.Contains(reply, os.Getenv("TMPDIR")) {
			t.Errorf("%s = %d %s; want a refusal with %q", name, status, reply, tc.want)
		}
	}
	mac := remoteClient(t, h.base, device)
	_, err := mac.SendAssistantChat(ctx, strings.Repeat("0", 32), wire.AssistantChatRequest{RequestID: "x", Prompt: "Look"}, picked(t, "a.txt", "a")...)
	wantCode(t, "unknown assistant", err, wire.CodeUnknownAssistant)
	if view := readChat(ctx, t, mac, ada.ID); len(view.Turns) != 0 {
		t.Errorf("chat = %s", dump(view))
	}
	if _, err = os.Stat(filepath.Join(e.dataDir, "attachments")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused file was kept: %v", err)
	}
	cleaned()

	// An upload names a file but never chooses where it is stored.
	e.f.stream = func(s *somaSession) { s.start(); s.answer("Seen.") }
	status, reply := postParts(ctx, t, h.base, device, ada.ID, []part{request, {"file", `../../..\\escape\\a.txt`, "a"}}, false)
	if status != http.StatusCreated {
		t.Fatalf("upload = %d %s", status, reply)
	}
	view, err := h.rt.ReadAssistantChat(ctx, ada.ID)
	if err != nil || len(view.Turns) != 1 {
		t.Fatalf("chat = %s, %v", dump(view), err)
	}
	stored := view.Turns[0].Attachments[0]
	if rel, relErr := filepath.Rel(filepath.Join(e.dataDir, "attachments"), stored.Path); relErr != nil || strings.HasPrefix(rel, "..") || strings.ContainsAny(stored.Name, `/\`) {
		t.Errorf("stored as %q at %q", stored.Name, stored.Path)
	}
	endHostedTurn(ctx, t, mac, view.Turns[0].RunID, "Seen.")
}

func TestRevokedDeviceCannotUploadOrRetrieve(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, answering(t, 1))
	h := e.servePersonal()
	ada := createHosted(ctx, t, h.rt, "ada")
	mac := remoteClient(t, h.base, e.pairDevice(ctx, "mac"))
	files := picked(t, "a.txt", "a")
	sent, err := mac.SendAssistantChat(ctx, ada.ID, wire.AssistantChatRequest{RequestID: "one", Prompt: "Look"}, files...)
	if err != nil {
		t.Fatal(err)
	}
	endHostedTurn(ctx, t, mac, sent.Run.RunID, "Seen.")
	if err = client.New(e.path).RevokeClient(ctx, "mac"); err != nil {
		t.Fatal(err)
	}
	_, err = mac.SendAssistantChat(ctx, ada.ID, wire.AssistantChatRequest{RequestID: "two", Prompt: "Look"}, files...)
	wantCode(t, "upload", err, wire.CodeRevoked)
	_, err = mac.AssistantAttachment(ctx, ada.ID, sent.Run.RunID, 0)
	wantCode(t, "retrieve", err, wire.CodeRevoked)
	e.wantModelRequests(1)
}

func TestConcurrentResendsOfAnUploadStartOneTurn(t *testing.T) {
	ctx := testCtx(t)
	cleaned := noSpool(t)
	e := newDurableEnv(t, answering(t, 1))
	h := e.servePersonal()
	ada := createHosted(ctx, t, h.rt, "ada")
	mac := remoteClient(t, h.base, e.pairDevice(ctx, "mac"))
	files := picked(t, "shot.png", string(shot))
	type outcome struct {
		resp wire.StartResponse
		err  error
	}
	const sends = 6
	results := make(chan outcome, sends)
	for range sends {
		go func() {
			resp, err := mac.SendAssistantChat(ctx, ada.ID, wire.AssistantChatRequest{RequestID: "one", Prompt: "Look"}, files...)
			results <- outcome{resp, err}
		}()
	}
	fresh, run := 0, ""
	for range sends {
		got := receive(ctx, t, results)
		if got.err != nil {
			t.Fatal(got.err)
		}
		if !got.resp.Duplicate {
			fresh++
		}
		if run != "" && got.resp.Run.RunID != run {
			t.Errorf("resend reported run %s, want %s", got.resp.Run.RunID, run)
		}
		run = got.resp.Run.RunID
	}
	if fresh != 1 {
		t.Errorf("%d turns started, want 1", fresh)
	}
	endHostedTurn(ctx, t, mac, run, "Seen.")
	e.wantModelRequests(1)
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	cleaned()
}

// The client that uploaded may leave before the turn is accepted; the turn
// still gets its files.
func TestUploadOutlivesItsClient(t *testing.T) {
	ctx := testCtx(t)
	cleaned := noSpool(t)
	e := newDurableEnv(t, answering(t, 1))
	entered, proceed := make(chan struct{}), make(chan struct{})
	rt := e.runtime(runtime.Seams{Barrier: func(name string) {
		if name == "before-input" {
			close(entered)
			<-proceed
		}
	}})
	th := serveHost(t, e.path, hosted.Options{Runtime: rt, Remote: &hosted.RemoteConfig{Address: "127.0.0.1:0"}})
	ada := createHosted(ctx, t, rt, "ada")
	device := e.pairDevice(ctx, "mac")
	mac := remoteClient(t, "https://"+th.host.RemoteAddr(), device)
	files := picked(t, "a.txt", "kept")
	sending, leave := context.WithCancel(ctx)
	left := make(chan error, 1)
	go func() {
		_, err := mac.SendAssistantChat(sending, ada.ID, wire.AssistantChatRequest{RequestID: "one", Prompt: "Look"}, files...)
		left <- err
	}()
	receive(ctx, t, entered)
	leave()
	if err := receive(ctx, t, left); !errors.Is(err, context.Canceled) {
		t.Fatalf("send = %v", err)
	}
	close(proceed)
	again, err := mac.SendAssistantChat(ctx, ada.ID, wire.AssistantChatRequest{RequestID: "one", Prompt: "Look"}, files...)
	if err != nil || !again.Duplicate {
		t.Fatalf("resend = %s, %v", dump(again), err)
	}
	endHostedTurn(ctx, t, mac, again.Run.RunID, "Seen.")
	if data, readErr := mac.AssistantAttachment(ctx, ada.ID, again.Run.RunID, 0); readErr != nil || string(data) != "kept" {
		t.Errorf("file = %q, %v", data, readErr)
	}
	if err := th.stop(); err != nil {
		t.Fatal(err)
	}
	cleaned()
}
