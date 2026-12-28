package runtime_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

var attachedPath = regexp.MustCompile(`- "notes\.txt" \([^)]*\): "([^"]+)"`)

func TestPinnedChatSendsAttachmentsToItsComputer(t *testing.T) {
	h, data := newPairedHost(t)
	remote, other := t.TempDir(), t.TempDir()
	id := h.connectNative(t, "target", remote, nil)
	h.connectNative(t, "other", other, nil)
	original := attachFile(t, "notes.txt", []byte("remember the milk"))
	gateway := newScripted(t, func(n int, req wire.Request) string {
		if n%2 == 1 {
			return answer("done")
		}
		found := attachedPath.FindStringSubmatch(allText(req))
		if found == nil {
			t.Errorf("request %d does not name the attachment", n)
			return answer("no attachment")
		}
		return calls(callBlock(fmt.Sprintf("send%d", n), "computer_transfer", fmt.Sprintf(`{"source":%q,"destination":"copy%d.txt"}`, found[1], n)))
	})
	var seen events
	if _, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "use it", Machine: id + "/" + remoteWorkspace, Model: gateway.model(), Attachments: []string{original}}, seen.observe); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(original); err != nil {
		t.Fatal(err)
	}
	reopened := runtime.New(runtime.Options{DataDir: data, Workspace: h.workspace})
	if _, err := reopened.Run(deadline(t), runtime.Request{Prompt: "again", Conversation: seen.accepted(t).ConversationID, Model: gateway.model()}, nil); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"copy0.txt", "copy2.txt"} {
		got, err := os.ReadFile(filepath.Join(remote, name)) //nolint:gosec // The path is inside the test's own directory.
		if err != nil || string(got) != "remember the milk" {
			t.Errorf("%s on the Computer = %q, %v; tool result: %s", name, got, err, toolResults(gateway.requests()[2*i+1]))
		}
		for _, dir := range []string{h.workspace, other} {
			if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
				t.Errorf("%s reached %s: %v", name, dir, err)
			}
		}
	}
}

func TestPinnedChatSendsNoOtherLocalFile(t *testing.T) {
	h, _ := newPairedHost(t)
	remote := t.TempDir()
	id := h.connectNative(t, "target", remote, nil)
	secret := filepath.Join(h.workspace, "private.txt")
	if err := os.WriteFile(secret, []byte("not attached"), 0o600); err != nil {
		t.Fatal(err)
	}
	notes := attachFile(t, "notes.txt", []byte("remember the milk"))
	for _, source := range []string{secret, "private.txt", filepath.Dir(notes)} {
		gateway := oneCall(t, "computer_transfer", fmt.Sprintf(`{"source":%q,"destination":"leak"}`, source))
		var seen events
		if _, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "use it", Machine: id + "/" + remoteWorkspace, Model: gateway.model(), Attachments: []string{notes}}, seen.observe); err != nil {
			t.Fatal(err)
		}
		if got := toolResults(gateway.requests()[1]); !strings.Contains(got, "only files attached to this conversation") {
			t.Errorf("source %q: tool result = %s", source, got)
		}
		if _, err := os.Stat(filepath.Join(remote, "leak")); !os.IsNotExist(err) {
			t.Errorf("source %q was sent: %v", source, err)
		}
	}
}
