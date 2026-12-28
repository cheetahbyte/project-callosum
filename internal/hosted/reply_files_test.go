//go:build darwin || linux

package hosted_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

func TestPairedClientReadsReplyFilesOnlyWhereTheyWereAttached(t *testing.T) {
	ctx := testCtx(t)
	const report = "quarterly report"
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		switch n {
		case 0:
			s.toolCall("a", "attach_file", `{"path":"shot.png"}`)
		case 1:
			s.toolCall("b", "attach_file", `{"path":"report.txt"}`)
		default:
			s.answer("Done.")
		}
	})
	for name, content := range map[string]string{"shot.png": string(shot), "report.txt": report} {
		if err := os.WriteFile(filepath.Join(e.workspace, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h := e.servePersonal()
	local := client.New(e.path)
	source := start(ctx, t, local, "one", "Send me the files")
	endHostedTurn(ctx, t, local, source.RunID, "Done.")
	other := start(ctx, t, local, "two", "Hello")
	endHostedTurn(ctx, t, local, other.RunID, "Done.")
	for _, name := range []string{"shot.png", "report.txt"} {
		if err := os.Remove(filepath.Join(e.workspace, name)); err != nil {
			t.Fatal(err)
		}
	}
	device := e.pairDevice(ctx, "mac")

	check := func(when string, c *client.Client) {
		t.Helper()
		view, err := c.Thread(ctx, source.ConversationID)
		if err != nil || len(view.Turns) != 1 || len(view.Turns[0].Outputs) != 2 || len(view.Turns[0].Attachments) != 0 {
			t.Fatalf("%s: thread = %s, %v; want two outputs", when, dump(view), err)
		}
		first, second := view.Turns[0].Outputs[0], view.Turns[0].Outputs[1]
		if first.Name != "shot.png" || first.MIME != "image/png" || first.Size != int64(len(shot)) || second.Name != "report.txt" || first.Path != "" || second.Path != "" {
			t.Errorf("%s: outputs = %s", when, dump(view.Turns[0].Outputs))
		}
		for i, want := range []string{string(shot), report} {
			got, readErr := c.ReplyFile(ctx, source.ConversationID, source.RunID, i)
			if readErr != nil || string(got) != want {
				t.Errorf("%s: file %d = %d bytes, %v", when, i, len(got), readErr)
			}
		}
		for what, target := range map[string]struct {
			conversation, run string
			index             int
			code              wire.ErrorCode
		}{
			"unknown conversation":       {strings.Repeat("0", 32), source.RunID, 0, wire.CodeUnknownConversation},
			"conversation prefix":        {source.ConversationID[:8], source.RunID, 0, wire.CodeUnknownConversation},
			"another conversation":       {other.ConversationID, source.RunID, 0, wire.CodeUnknownReplyFile},
			"another conversation's run": {source.ConversationID, other.RunID, 0, wire.CodeUnknownReplyFile},
			"run prefix":                 {source.ConversationID, source.RunID[:8], 0, wire.CodeUnknownReplyFile},
			"a path as run":              {source.ConversationID, "../" + source.RunID, 0, wire.CodeUnknownReplyFile},
			"past the end":               {source.ConversationID, source.RunID, 2, wire.CodeUnknownReplyFile},
		} {
			data, readErr := c.ReplyFile(ctx, target.conversation, target.run, target.index)
			wantCode(t, when+": "+what, readErr, target.code)
			if data != nil {
				t.Errorf("%s: %s returned %d bytes", when, what, len(data))
			}
		}
	}
	mac := remoteClient(t, h.base, device)
	check("paired", mac)
	check("socket", local)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if data, err := mac.ReplyFile(cancelled, source.ConversationID, source.RunID, 0); !errors.Is(err, context.Canceled) || data != nil {
		t.Errorf("cancelled read = %d bytes, %v", len(data), err)
	}
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	h = e.servePersonal()
	mac = remoteClient(t, h.base, device)
	check("after restart", mac)

	copies, err := filepath.Glob(filepath.Join(e.dataDir, "attachments", "*", "report.txt"))
	if err != nil || len(copies) != 1 {
		t.Fatalf("saved copies = %v, %v; want one", copies, err)
	}
	if err = os.WriteFile(copies[0], []byte(strings.Repeat("x", len(report))), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := mac.ReplyFile(ctx, source.ConversationID, source.RunID, 1)
	wantCode(t, "changed copy", err, wire.CodeUnknownReplyFile)
	if data != nil {
		t.Errorf("changed copy returned %q", data)
	}
	if strings.Contains(err.Error(), e.dataDir) || strings.Contains(err.Error(), e.workspace) {
		t.Errorf("refusal names a host path: %v", err)
	}

	if err = client.New(e.path).RevokeClient(ctx, "mac"); err != nil {
		t.Fatal(err)
	}
	_, err = mac.ReplyFile(ctx, source.ConversationID, source.RunID, 0)
	wantCode(t, "revoked", err, wire.CodeRevoked)
}
