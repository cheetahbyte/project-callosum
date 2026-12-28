package runtime_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func writeFiles(t *testing.T, dir string, files map[string][]byte) {
	t.Helper()
	for name, data := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func attachCall(id, args string) string { return callBlock(id, "attach_file", args) }

func outputs(t *testing.T, rt *runtime.Runtime, conversation string) []runtime.AttachmentItem {
	t.Helper()
	view, err := rt.ReadConversation(deadline(t), conversation)
	if err != nil {
		t.Fatal(err)
	}
	return view.Turns[len(view.Turns)-1].Outputs
}

func operationID(t *testing.T, req wire.Request) string {
	t.Helper()
	var report struct {
		OperationID string `json:"operation_id"`
	}
	if err := json.Unmarshal([]byte(lastText(req)), &report); err != nil || report.OperationID == "" {
		t.Errorf("no operation ID in %q", lastText(req))
	}
	return report.OperationID
}

func TestAttachedFilesSurviveTheirOriginalsAndAReload(t *testing.T) {
	rt, dir, data := host(t, runtime.Seams{})
	document := []byte("%PDF-1.7\nprivate-document-body")
	writeFiles(t, dir, map[string][]byte{"out/shot.png": pngBytes, "report.pdf": document})
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(attachCall("a", `{"path":"out/shot.png"}`), attachCall("b", `{"path":"./report.pdf"}`))
		}
		return answer("attached")
	})
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: "send them", Model: gateway.model(), Retain: true}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", res, err)
	}
	for _, name := range []string{"out/shot.png", "report.pdf"} {
		if err = os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	fresh := runtime.New(runtime.Options{DataDir: data, Workspace: dir})
	id := seen.accepted(t).ConversationID
	got := outputs(t, fresh, id)
	if len(got) != 2 || got[0].Name != "shot.png" || !got[0].Image || got[1].Name != "report.pdf" || got[1].Image {
		t.Fatalf("outputs = %+v", got)
	}
	for i, want := range [][]byte{pngBytes, document} {
		if saved, readErr := fresh.ReadReplyFile(deadline(t), id, res.RunID, i); readErr != nil || !bytes.Equal(saved, want) {
			t.Errorf("file %d = %d bytes, %v", i, len(saved), readErr)
		}
	}
	sent := toolResults(gateway.requests()[1])
	if strings.Contains(sent, "private-document-body") || strings.Contains(sent, data) || strings.Contains(sent, dir) || !strings.Contains(sent, `"status":"attached"`) {
		t.Errorf("receipt = %s", sent)
	}
	if n := imageBlocks(gateway.requests()[1]); n != 0 {
		t.Errorf("the model was sent %d images", n)
	}
	rec, err := fresh.RunRecord(deadline(t), res.RunID)
	if err != nil || !slices.Equal(operations(rec), []string{"attach_file:allowed:ok:none", "attach_file:allowed:ok:none"}) {
		t.Errorf("operations = %v, %v", operations(rec), err)
	}
}

func TestAttachFileRefusesUnsafeLocalFiles(t *testing.T) {
	rt, dir, _ := host(t, runtime.Seams{})
	outside := attachFile(t, "secret.txt", []byte("outside-secret"))
	writeFiles(t, dir, map[string][]byte{"empty.txt": nil, "big.bin": make([]byte, 20<<20+1), "folder/a.txt": []byte("a")})
	if err := os.Symlink(outside, filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	paths := []string{"empty.txt", "big.bin", "folder", "link.txt", "pipe", "missing.txt", "../secret.txt", outside}
	gateway := newScripted(t, func(n int, req wire.Request) string {
		if n > 0 && !req.Messages[len(req.Messages)-1].IsError {
			t.Errorf("%s was accepted: %s", paths[n-1], lastText(req))
		}
		if n > 0 && (strings.Contains(lastText(req), dir) || strings.Contains(lastText(req), "outside-secret")) {
			t.Errorf("%s: the refusal leaks: %s", paths[n-1], lastText(req))
		}
		if n < len(paths) {
			return calls(attachCall(fmt.Sprint("c", n), fmt.Sprintf(`{"path":%q}`, paths[n])))
		}
		return answer("done")
	})
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: "send", Model: gateway.model()}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", res, err)
	}
	if got := outputs(t, rt, seen.accepted(t).ConversationID); len(got) != 0 {
		t.Errorf("outputs = %+v", got)
	}
}

func TestAttachFileRefusesHardLinkedAndPrivateLocalFiles(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(dir, "home")
	t.Setenv("HOME", home)
	data := filepath.Join(dir, "data")
	writeFiles(t, dir, map[string][]byte{
		"data/private": []byte("private-state"), "home/.callosum/key": []byte("private-state"),
		"data/workspaces/project/a.txt": []byte("worktree"),
	})
	if err = os.Chmod(data, 0o700); err != nil { //nolint:gosec // G302: a private directory
		t.Fatal(err)
	}
	if err = os.Link(filepath.Join(data, "private"), filepath.Join(dir, "shared")); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink("home/.callosum/key", filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"shared": "hard link", "data/history.db": "private", "home/.callosum/key": "private", "alias": "private", "data/workspaces/project/a.txt": ""}
	paths := slices.Sorted(maps.Keys(want))
	gateway := newScripted(t, func(n int, req wire.Request) string {
		if n > 0 {
			reason, failed := want[paths[n-1]], req.Messages[len(req.Messages)-1].IsError
			if failed != (reason != "") || !strings.Contains(lastText(req), reason) || strings.Contains(lastText(req), "private-state") {
				t.Errorf("%s: %s", paths[n-1], lastText(req))
			}
		}
		if n < len(paths) {
			return calls(attachCall(fmt.Sprint("c", n), fmt.Sprintf(`{"path":%q}`, paths[n])))
		}
		return answer("done")
	})
	rt := runtime.New(runtime.Options{DataDir: data, Workspace: dir})
	var seen events
	if _, err = rt.Run(deadline(t), runtime.Request{Prompt: "send", Model: gateway.model()}, seen.observe); err != nil {
		t.Fatal(err)
	}
	if got := outputs(t, rt, seen.accepted(t).ConversationID); len(got) != 1 || got[0].Name != "a.txt" {
		t.Errorf("outputs = %+v", got)
	}
}

func TestAssistantChatAttachesOnlyFromItsOwnDirectory(t *testing.T) {
	rt, _, data := host(t, runtime.Seams{})
	ada, bob := createAssistant(t, rt, "ada"), createAssistant(t, rt, "bob")
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n > 0 {
			return answer("done")
		}
		dir := filepath.Join(data, "assistant-chats", ada.ID)
		if err := os.WriteFile(filepath.Join(dir, "report.txt"), []byte("report"), 0o600); err != nil {
			t.Error(err)
		}
		if err := os.Symlink(filepath.Join("..", bob.ID, "SOUL.md"), filepath.Join(dir, "other")); err != nil {
			t.Error(err)
		}
		return calls(attachCall("a", `{"path":"report.txt"}`), attachCall("b", `{"path":"other"}`))
	})
	if _, err := rt.AssistantChat(deadline(t), ada.ID, "send the report", runtime.AgentRunOptions{Model: gateway.model()}); err != nil {
		t.Fatal(err)
	}
	view, err := rt.ReadAssistantChat(deadline(t), ada.ID)
	if err != nil || len(view.Turns) != 1 || len(view.Turns[0].Outputs) != 1 || view.Turns[0].Outputs[0].Name != "report.txt" {
		t.Errorf("chat = %+v, %v; results %s", view.Turns, err, toolResults(gateway.requests()[1]))
	}
}

func TestAReplyTakesAtMostTenFiles(t *testing.T) {
	rt, dir, _ := host(t, runtime.Seams{})
	writeFiles(t, dir, map[string][]byte{"a.txt": []byte("a")})
	gateway := newScripted(t, func(n int, req wire.Request) string {
		if n == 11 && !req.Messages[len(req.Messages)-1].IsError {
			t.Errorf("the eleventh file was accepted: %s", lastText(req))
		}
		if n < 11 {
			return calls(attachCall(fmt.Sprint("c", n), `{"path":"a.txt"}`))
		}
		return answer("done")
	})
	var seen events
	if _, err := rt.Run(deadline(t), runtime.Request{Prompt: "send", Model: gateway.model()}, seen.observe); err != nil {
		t.Fatal(err)
	}
	if got := outputs(t, rt, seen.accepted(t).ConversationID); len(got) != 10 {
		t.Errorf("%d files were attached", len(got))
	}
}

func TestOnlyTheSavedRootRunCanAttachFiles(t *testing.T) {
	rt, dir, _ := host(t, runtime.Seams{})
	writeFiles(t, dir, map[string][]byte{"a.txt": []byte("a")})
	ephemeral := oneCall(t, "attach_file", `{"path":"a.txt"}`)
	if _, err := rt.Run(deadline(t), runtime.Request{Prompt: "send", Model: ephemeral.model(), Ephemeral: true}, nil); err != nil {
		t.Fatal(err)
	}
	if reqs := ephemeral.requests(); slices.Contains(toolNames(reqs[0]), "attach_file") || !strings.Contains(toolResults(reqs[1]), "unknown tool") {
		t.Error("an ephemeral run can attach files")
	}
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		if strings.Contains(req.Messages[0].Blocks[0].Text, "child-brief") {
			if slices.Contains(toolNames(req), "attach_file") {
				t.Error("a delegated run is offered attach_file, but its reply is never shown")
			}
			return answer("done")
		}
		if len(req.Messages) == 1 {
			return calls(callBlock("p1", "delegate", `{"brief":"child-brief"}`))
		}
		return answer("done")
	})
	if _, err := rt.Run(deadline(t), runtime.Request{Prompt: "delegate", Model: gateway.model()}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestAttachFileReadsOnlyTheNamedComputer(t *testing.T) {
	h, _ := newPairedHost(t)
	first, second := t.TempDir(), t.TempDir()
	binary := []byte("\x00\xffsecond-binary")
	writeFiles(t, h.workspace, map[string][]byte{"a.bin": []byte("local")})
	writeFiles(t, first, map[string][]byte{"a.bin": []byte("first")})
	writeFiles(t, second, map[string][]byte{"a.bin": binary})
	h.connectNative(t, "first", first, nil)
	id := h.connectNative(t, "second", second, nil)
	off, _ := h.pair(t, "asleep")
	target := func(computer string) string {
		return fmt.Sprintf(`{"path":"a.bin","computer":%q,"workspace":"docs"}`, computer)
	}
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(attachCall("a", target(id)), attachCall("b", target(off)))
		}
		return answer("done")
	})
	var seen events
	res, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "send", Model: gateway.model()}, seen.observe)
	if err != nil {
		t.Fatal(err)
	}
	conversation := seen.accepted(t).ConversationID
	if got := outputs(t, h.rt, conversation); len(got) != 1 {
		t.Fatalf("outputs = %+v; results %s", got, toolResults(gateway.requests()[1]))
	}
	if data, err := h.rt.ReadReplyFile(deadline(t), conversation, res.RunID, 0); err != nil || !bytes.Equal(data, binary) {
		t.Errorf("file = %q, %v", data, err)
	}
}

func TestExplicitLocalMachineCannotAttachFromAComputer(t *testing.T) {
	h, _ := newPairedHost(t)
	dir := t.TempDir()
	writeFiles(t, dir, map[string][]byte{"a.txt": []byte("remote")})
	id := h.connectNative(t, "guest", dir, nil)
	gateway := oneCall(t, "attach_file", fmt.Sprintf(`{"path":"a.txt","computer":%q,"workspace":"docs"}`, id))
	var seen events
	if _, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "send", Machine: "local", Model: gateway.model()}, seen.observe); err != nil {
		t.Fatal(err)
	}
	if got := outputs(t, h.rt, seen.accepted(t).ConversationID); len(got) != 0 {
		t.Errorf("outputs = %+v", got)
	}
}

func TestPinnedMachineAttachesItsFilesAndScreenshotsAndReleasesItsDesktop(t *testing.T) {
	h, data := newPairedHost(t)
	dir := t.TempDir()
	writeFiles(t, dir, map[string][]byte{"a.txt": []byte("pinned")})
	writeFiles(t, h.workspace, map[string][]byte{"a.txt": []byte("local"), "only-local.txt": []byte("local")})
	driver, other := &fakeDriver{png: fixturePNG(t)}, &fakeDriver{}
	h.connectNative(t, "other", t.TempDir(), other)
	id := h.connectNative(t, "pinned", dir, driver)
	var shot string
	gateway := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			return calls(callBlock("s", "computer_desktop", `{"action":"screenshot","window":7}`))
		case 1:
			shot = operationID(t, req)
			return calls(callBlock("t", "computer_desktop", `{"action":"type","window":7,"text":"private-typed"}`))
		case 2:
			return calls(attachCall("a", `{"path":"a.txt"}`), attachCall("b", fmt.Sprintf(`{"screenshot":%q}`, shot)), attachCall("c", `{"path":"only-local.txt"}`))
		}
		return answer("done")
	})
	var seen events
	res, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "look", Machine: id + "/" + remoteWorkspace, Model: gateway.model()}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", res, err)
	}
	if imageBlocks(gateway.requests()[1]) != 1 {
		t.Error("the model was not shown the screenshot")
	}
	acts, released := driver.state()
	if len(acts) != 2 || acts[0].Run != res.RunID || released != 1 {
		t.Errorf("the pinned desktop saw %+v and %d releases", acts, released)
	}
	if acts, _ := other.state(); len(acts) != 0 {
		t.Errorf("another desktop saw %+v", acts)
	}
	fresh := runtime.New(runtime.Options{DataDir: data, Workspace: h.workspace})
	conversation := seen.accepted(t).ConversationID
	if got := outputs(t, fresh, conversation); len(got) != 2 {
		t.Fatalf("outputs = %+v; results %s", got, toolResults(gateway.requests()[3]))
	}
	for i, want := range [][]byte{[]byte("pinned"), driver.png} {
		if data, err := fresh.ReadReplyFile(deadline(t), conversation, res.RunID, i); err != nil || !bytes.Equal(data, want) {
			t.Errorf("file %d = %q, %v", i, data, err)
		}
	}
	for _, e := range seen.of(runtime.EventProgress) {
		if strings.Contains(fmt.Sprintf("%+v", e.Progress), "private-typed") {
			t.Error("typed text appears in an event")
		}
	}
}

func TestScreenshotsAreNeitherSharedByThemselvesNorAcrossRuns(t *testing.T) {
	h, _ := newPairedHost(t)
	id := h.connectNative(t, "guest", t.TempDir(), &fakeDriver{png: fixturePNG(t)})
	var shot string
	gateway := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			return calls(callBlock("s", "computer_desktop", fmt.Sprintf(`{"computer":%q,"action":"screenshot","window":7}`, id)))
		case 1:
			shot = operationID(t, req)
		case 2:
			return calls(attachCall("a", fmt.Sprintf(`{"screenshot":%q}`, shot)))
		case 3:
			if !strings.Contains(lastText(req), "no saved screenshot of this run") {
				t.Errorf("result = %s", lastText(req))
			}
		}
		return answer("done")
	})
	var seen events
	if _, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "look", Model: gateway.model()}, seen.observe); err != nil {
		t.Fatal(err)
	}
	conversation := seen.accepted(t).ConversationID
	if got := outputs(t, h.rt, conversation); len(got) != 0 {
		t.Errorf("a screenshot was shared by itself: %+v", got)
	}
	if _, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "send it", Conversation: conversation, Model: gateway.model()}, nil); err != nil {
		t.Fatal(err)
	}
	if got := outputs(t, h.rt, conversation); len(got) != 0 {
		t.Errorf("a screenshot of an earlier run was attached: %+v", got)
	}
}

func TestLostPinnedComputerIsNotReplacedByLocalFiles(t *testing.T) {
	h, _ := newPairedHost(t)
	dir := t.TempDir()
	writeFiles(t, dir, map[string][]byte{"a.txt": []byte("pinned")})
	writeFiles(t, h.workspace, map[string][]byte{"a.txt": []byte("local")})
	id := h.connectNative(t, "pinned", dir, nil)
	gateway := newScripted(t, func(n int, req wire.Request) string {
		if n == 0 {
			if err := h.hub.Revoke(id); err != nil {
				t.Error(err)
			}
			return calls(attachCall("a", `{"path":"a.txt"}`))
		}
		if !req.Messages[len(req.Messages)-1].IsError {
			t.Errorf("result = %s", lastText(req))
		}
		return answer("done")
	})
	var seen events
	if _, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "send", Machine: id + "/" + remoteWorkspace, Model: gateway.model()}, seen.observe); err != nil {
		t.Fatal(err)
	}
	if got := outputs(t, h.rt, seen.accepted(t).ConversationID); len(got) != 0 {
		t.Errorf("outputs = %+v", got)
	}
}

func TestCancelledPinnedDesktopIsReleased(t *testing.T) {
	h, _ := newPairedHost(t)
	driver := &fakeDriver{clicked: make(chan struct{})}
	id := h.connectNative(t, "guest", t.TempDir(), driver)
	gateway := oneCall(t, "computer_desktop", `{"action":"click","window":7,"element":"3"}`)
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	go func() { <-driver.clicked; cancel() }()
	res, err := h.rt.Run(ctx, runtime.Request{Prompt: "click", Machine: id + "/" + remoteWorkspace, Model: gateway.model()}, nil)
	if err != nil || res.Outcome != inference.OutcomeCancelled {
		t.Fatalf("run: %+v, %v", res, err)
	}
	if acts, released := driver.state(); len(acts) != 1 || released != 1 {
		t.Errorf("after cancellation: %d actions, %d releases", len(acts), released)
	}
}

func TestCancelledAttachPublishesNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	rt, dir, _ := host(t, runtime.Seams{Barrier: func(name string) {
		if name == "before-reply-file" {
			cancel()
		}
	}})
	writeFiles(t, dir, map[string][]byte{"a.txt": []byte("a")})
	gateway := oneCall(t, "attach_file", `{"path":"a.txt"}`)
	var seen events
	res, err := rt.Run(ctx, runtime.Request{Prompt: "send", Model: gateway.model()}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCancelled {
		t.Fatalf("run: %+v, %v", res, err)
	}
	if got := outputs(t, rt, seen.accepted(t).ConversationID); len(got) != 0 {
		t.Errorf("outputs = %+v", got)
	}
	rec, err := rt.RunRecord(deadline(t), res.RunID)
	if err != nil || !slices.Equal(operations(rec), []string{"attach_file:allowed:cancelled:none"}) {
		t.Errorf("operations = %v, %v", operations(rec), err)
	}
}
