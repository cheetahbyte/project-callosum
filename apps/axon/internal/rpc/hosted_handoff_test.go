package rpc

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/compact"
	"github.com/cheetahbyte/axon/internal/core"
)

// Stall only the summary request, simulating a provider the user can abort.
// The real Hub still handles the prompt, handoff, and persistence.
type handoffProvider struct {
	requested chan core.Request
	release   chan struct{}
}

func (p handoffProvider) Stream(ctx context.Context, req core.Request, _ func(core.Delta)) (core.Message, error) {
	text := "Initial reply"
	if req.System == compact.SystemPrompt {
		p.requested <- req
		select {
		case <-p.release:
			text = "## Next Steps\nFinish the migration."
		case <-ctx.Done():
			return core.Message{}, ctx.Err()
		}
	}
	return core.Message{Role: core.RoleAssistant, StopReason: core.StopEnd, Blocks: []core.Block{{Type: core.BlockText, Text: text}}}, nil
}

func TestHostedHandoff(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	for _, abort := range []bool{false, true} {
		name := "writes the document beside the old log"
		if abort {
			name = "abort keeps the old session and returns no document"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("AXON_HOME", root)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			provider := handoffProvider{make(chan core.Request, 1), make(chan struct{})}
			cwd := t.TempDir()
			var cfg startupConfig
			cfg.StorageDir = root
			dummy := "unused"
			cfg.ScriptedModel.Replies = []scriptReply{{Blocks: []scriptBlock{{Type: "text", Text: &dummy}}}}
			hub, err := NewHub(ctx, HubOptions{App: app.Options{Cwd: cwd}, open: func(ctx context.Context, o app.Options) (*sessionRuntime, error) {
				if err := cfg.apply(ctx, &o); err != nil {
					return nil, err
				}
				o.Provider = provider
				return startSession(ctx, o)
			}})
			if err != nil {
				t.Fatal(err)
			}
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ln.Close() }()
			done := make(chan error, 1)
			go func() { done <- hub.Serve(ln) }()
			conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", ln.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			cl := NewClient(conn, conn)
			defer func() { _ = cl.Close() }()
			hello, err := cl.Hello(ctx)
			if err != nil {
				t.Fatal(err)
			}
			promptOp, err := cl.Prompt(ctx, "Migrate this workspace", nil)
			if err != nil {
				t.Fatal(err)
			}
			finished := func(op string) Notification {
				return waitNote(t, cl.Notifications(), func(n Notification) bool { return n.OpFinished != nil && n.OperationID == op })
			}
			if got := finished(promptOp).OpFinished; got.Outcome != "completed" {
				t.Fatalf("prompt: %+v", got)
			}

			const instructions = "Focus on outstanding migration tasks."
			type outcome struct {
				result HandoffResult
				err    error
			}
			response := make(chan outcome, 1)
			go func() {
				result, err := cl.Handoff(ctx, instructions)
				response <- outcome{result, err}
			}()
			started := waitNote(t, cl.Notifications(), func(n Notification) bool { return n.OpStarted != nil && n.OpStarted.Kind == "handoff" })
			req := awaitDriver(t, provider.requested)
			if prompt := req.Messages[0].Blocks[0].Text; !strings.Contains(prompt, instructions) || !strings.Contains(prompt, "Migrate this workspace") {
				t.Fatalf("summary request lacks instructions or old conversation: %q", prompt)
			}
			if abort {
				if err := cl.Abort(ctx, started.OperationID); err != nil {
					t.Fatal(err)
				}
			} else {
				close(provider.release)
			}
			out := awaitDriver(t, response)
			fin := finished(started.OperationID).OpFinished
			docs, err := filepath.Glob(filepath.Join(root, "sessions", "*", hello.State.SessionID+".handoff.md"))
			if err != nil {
				t.Fatal(err)
			}
			if abort {
				var rpcErr *Error
				if !errors.As(out.err, &rpcErr) || rpcErr.Code != "cancelled" || out.result != (HandoffResult{}) || fin.Outcome != "aborted" || len(docs) != 0 {
					t.Fatalf("abort returned %+v, %v; finish %+v; files %v", out.result, out.err, fin, docs)
				}
			} else {
				if out.err != nil || fin.Outcome != "completed" || len(docs) != 1 || docs[0] != out.result.Path {
					t.Fatalf("handoff returned %+v, %v; finish %+v; files %v", out.result, out.err, fin, docs)
				}
				text, err := os.ReadFile(docs[0])
				if err != nil || string(text) != out.result.Text || !strings.Contains(string(text), "Finish the migration.") || !strings.Contains(string(text), "## Files Changed") || !strings.Contains(string(text), "## Last Check") {
					t.Fatalf("handoff file = %q, %v", text, err)
				}
			}
			state, err := cl.State(ctx)
			if err != nil || state.Running || state.SessionID != hello.State.SessionID {
				t.Fatalf("old session state = %+v, %v", state, err)
			}
			if err := cl.Shutdown(ctx); err != nil {
				t.Fatal(err)
			}
			if err := awaitDriver(t, done); err != nil {
				t.Fatal(err)
			}
		})
	}
}
