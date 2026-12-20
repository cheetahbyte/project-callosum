package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestWriteGrant(t *testing.T) {
	for _, grant := range []string{"--read-only", "--allow-write"} {
		t.Run(grant, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.WriteFile("color", []byte("red"), 0600); err != nil {
				t.Fatal(err)
			}
			writable := grant == "--allow-write"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body wire.StreamRequest
				if r.URL.Path != "/v1/stream" || json.NewDecoder(r.Body).Decode(&body) != nil {
					t.Error("unexpected request")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				req := body.Request
				offered := map[string]bool{}
				for _, tool := range req.Tools {
					offered[tool.Name] = true
				}
				if offered["write"] != writable || offered["edit"] != writable || offered["shell"] {
					t.Errorf("unexpected tools %v", offered)
				}
				w.Header().Set("Soma-Protocol", "2")
				w.Header().Set("Content-Type", "application/x-ndjson")
				writeFixtureLine(t, w, `{"stream":"workspace"}`)
				last := req.Messages[len(req.Messages)-1]
				switch last.CallID {
				case "":
					writeFixtureLine(t, w, `{"done":true,"message":{"role":"assistant","blocks":[{"type":"tool_call","callId":"lookup","name":"read","args":{"path":"color"}}],"stopReason":"tool_calls"}}`)
				case "lookup":
					var read struct{ Revision string }
					if err := json.Unmarshal([]byte(last.Blocks[0].Text), &read); err != nil || writable && read.Revision == "" {
						t.Error("missing read result")
						return
					}
					if _, err := fmt.Fprintf(w, `{"done":true,"message":{"role":"assistant","blocks":[{"type":"tool_call","callId":"replace","name":"edit","args":{"path":"color","revision":%q,"old":"red","new":"blue"}}],"stopReason":"tool_calls"}}`+"\n", read.Revision); err != nil {
						t.Errorf("write fixture response: %v", err)
					}
				case "replace":
					if last.IsError == writable {
						t.Errorf("unexpected edit outcome: %s", last.Blocks[0].Text)
					}
					writeFixtureLine(t, w, `{"done":true,"message":{"role":"assistant","blocks":[{"type":"text","text":"finished"}],"stopReason":"stop"}}`)
				default:
					t.Error("unexpected call ID")
				}
			}))
			defer server.Close()
			t.Setenv("SOMA_URL", server.URL)
			t.Setenv("SOMA_TOKEN", "fixture-token")
			t.Setenv("SOMA_MODEL", "fixture-model")
			t.Setenv("SOMA_UPSTREAM", "fixture")
			var out, diag bytes.Buffer
			status := run([]string{"--ephemeral", grant, "--timeout", "5s", "change color"}, &out, &diag)
			got, err := os.ReadFile("color")
			want := "red"
			if writable {
				want = "blue"
			}
			if status != 0 || out.String() != "finished" || err != nil || string(got) != want || strings.Contains(diag.String(), `changed="color"`) != writable {
				t.Fatalf("status=%d stdout=%q file=%q error=%v stderr=%q", status, out.String(), got, err, diag.String())
			}
		})
	}
}
