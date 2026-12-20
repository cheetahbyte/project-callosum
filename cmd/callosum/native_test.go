package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestNativeGrant(t *testing.T) {
	for _, grant := range []string{"--read-only", "--allow-write", "--allow-native"} {
		t.Run(grant, func(t *testing.T) {
			t.Chdir(t.TempDir())
			native := grant == "--allow-native"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body wire.StreamRequest
				if r.URL.Path != "/v1/stream" || json.NewDecoder(r.Body).Decode(&body) != nil {
					t.Error("unexpected request")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				req := body.Request
				offered := false
				for _, tool := range req.Tools {
					if tool.Name == "shell" {
						offered = true
					}
				}
				if offered != native {
					t.Errorf("shell offered=%t", offered)
				}
				w.Header().Set("Soma-Protocol", "2")
				w.Header().Set("Content-Type", "application/x-ndjson")
				writeFixtureLine(t, w, `{"stream":"workspace"}`)
				last := req.Messages[len(req.Messages)-1]
				if last.CallID == "" {
					writeFixtureLine(t, w, `{"done":true,"message":{"role":"assistant","blocks":[{"type":"tool_call","callId":"task1","name":"shell","args":{"command":"printf marker > proof; printf private-output; exit 7"}}],"stopReason":"tool_calls"}}`)
					return
				}
				if last.CallID != "task1" || len(last.Blocks) == 0 {
					t.Error("missing paired result")
					return
				}
				if native {
					var got struct {
						Status   string
						Stdout   string
						ExitCode int `json:"exit_code"`
					}
					if json.Unmarshal([]byte(last.Blocks[0].Text), &got) != nil || got.Status != "exited" || got.Stdout != "private-output" || got.ExitCode != 7 {
						t.Errorf("unexpected result %q", last.Blocks[0].Text)
					}
				} else if !last.IsError {
					t.Error("expected rejected shell request")
				}
				writeFixtureLine(t, w, `{"done":true,"message":{"role":"assistant","blocks":[{"type":"text","text":"finished"}],"stopReason":"stop"}}`)
			}))
			defer server.Close()
			t.Setenv("SOMA_URL", server.URL)
			t.Setenv("SOMA_TOKEN", "fixture-token")
			t.Setenv("SOMA_MODEL", "fixture-model")
			t.Setenv("SOMA_UPSTREAM", "fixture")
			var out, diag bytes.Buffer
			status := run([]string{"--ephemeral", grant, "--timeout", "5s", "run test"}, &out, &diag)
			got, err := os.ReadFile("proof")
			if native && (err != nil || string(got) != "marker") || !native && !os.IsNotExist(err) {
				t.Errorf("unexpected effects: %q, %v", got, err)
			}
			if status != 0 || out.String() != "finished" || strings.Contains(diag.String(), "private-output") || strings.Contains(diag.String(), "exit_code=7") != native {
				t.Fatalf("status=%d stdout=%q stderr=%q", status, out.String(), diag.String())
			}
		})
	}
}
