package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

// The host reads the file, copies it and shows it in the saved conversation.
func TestAttachmentsThroughTheHostAndTheCommand(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("answer") })
	ws, env := t.TempDir(), hostEnv(p, shortHome(t))
	file := filepath.Join(ws, "notes with space.txt")
	if err := os.WriteFile(file, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	host, _ := served(t, ws, env)
	bridgeRefused(t, ws, env, request(map[string]any{"op": "start", "request_id": "gone", "prompt": "p", "attachments": []string{file + ".gone"}}), wire.CodeInvalidRequest)
	first := bridgeOne(t, ws, env, request(map[string]any{"op": "start", "request_id": "one", "prompt": "read this", "attachments": []string{file}}))
	p.next(0)
	if _, code := bridge(t, ws, env, request(map[string]any{"op": "observe", "run_id": first.Run.RunID})); code != 0 {
		t.Fatalf("observe exited %d", code)
	}
	stopHost(t, host)
	startSessionHost(t, ws, env)

	// A relative path is resolved where the command runs.
	if _, diag, code := runChild(t, ws, env, "--attach", "notes with space.txt", "resume", first.Run.ConversationID, "again"); code != 0 {
		t.Fatalf("resume exited %d: %s", code, diag)
	}
	out, diag, code := runChild(t, ws, env, "read", "conversation", first.Run.ConversationID)
	if code != 0 || strings.Count(out, `"name":"notes with space.txt","mime":"text/plain","size":5`) != 2 {
		t.Fatalf("read exited %d: %s%s", code, out, diag)
	}
	if _, diag, code := runChild(t, ws, env, "--attach", "missing.txt", "--", "look"); code == 0 || !strings.Contains(diag, `cannot attach "missing.txt": the file does not exist`) || strings.Contains(diag, ws) {
		t.Fatalf("missing file: exited %d with %q", code, diag)
	}
	for _, args := range [][]string{{"--attach", " ", "--", "look"}, {"--attach", "notes with space.txt", "read", "threads"}} {
		if _, _, code := runChild(t, ws, env, args...); code != 2 {
			t.Errorf("%v exited %d, want a usage error", args, code)
		}
	}
}
