package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestWorkspaceGrant(t *testing.T) {
	for _, granted := range []bool{false, true} {
		t.Run(fmt.Sprintf("read-only=%t", granted), func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.WriteFile("note.txt", []byte("marker-734"), 0600); err != nil {
				t.Fatal(err)
			}
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body wire.StreamRequest
				if r.URL.Path != "/v1/stream" || json.NewDecoder(r.Body).Decode(&body) != nil {
					t.Error("unexpected request")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				req := body.Request
				if !granted && len(req.Tools) > 0 {
					t.Error("tools offered without grant")
				}
				if granted {
					names := map[string]bool{}
					for _, tool := range req.Tools {
						names[tool.Name] = true
					}
					if len(names) != 4 || !names["read"] || !names["list"] || !names["find"] || !names["grep"] {
						t.Errorf("unexpected tools: %v", names)
					}
				}
				w.Header().Set("Soma-Protocol", "2")
				w.Header().Set("Content-Type", "application/x-ndjson")
				writeFixtureLine(t, w, `{"stream":"workspace"}`)
				if requests.Add(1) == 1 {
					writeFixtureLine(t, w, `{"done":true,"message":{"role":"assistant","blocks":[{"type":"tool_call","callId":"lookup","name":"read","args":{"path":"note.txt"}}],"stopReason":"tool_calls"}}`)
					return
				}
				if len(req.Messages) < 3 {
					t.Error("missing tool exchange")
					return
				}
				last := req.Messages[len(req.Messages)-1]
				if last.Role != "tool" || last.CallID != "lookup" || len(last.Blocks) == 0 || !strings.Contains(last.Blocks[0].Text, "marker-734") {
					t.Error("expected file contents paired with lookup")
				}
				writeFixtureLine(t, w, `{"done":true,"message":{"role":"assistant","blocks":[{"type":"text","text":"found"}],"stopReason":"stop"}}`)
			}))
			defer server.Close()
			t.Setenv("SOMA_URL", server.URL)
			t.Setenv("SOMA_TOKEN", "fixture-token")
			t.Setenv("SOMA_UPSTREAM", "fixture")
			t.Setenv("SOMA_MODEL", "fixture-model")
			args := []string{"--ephemeral", "--timeout", "5s"}
			if granted {
				args = append(args, "--read-only")
			}
			var out, diag bytes.Buffer
			status := run(append(args, "inspect file"), &out, &diag)
			if strings.Contains(diag.String(), "marker-734") {
				t.Error("file contents leaked into diagnostics")
			}
			if granted {
				if status != 0 || requests.Load() != 2 || out.String() != "found" || !strings.Contains(diag.String(), "tool=read") {
					t.Fatalf("status=%d requests=%d stdout=%q stderr=%q", status, requests.Load(), out.String(), diag.String())
				}
			} else if status != 1 || requests.Load() != 1 || out.Len() != 0 {
				t.Fatalf("unexpected access: status=%d requests=%d", status, requests.Load())
			}
		})
	}
}
