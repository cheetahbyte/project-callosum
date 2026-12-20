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

// TestNativeRepair scripts a model that runs a failing check, reads the
// fixture, edits it with the returned revision and reruns the check as proof.
func TestNativeRepair(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("answer", []byte("broken\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const check = `{"command":"grep -qx fixed answer"}`
	shellResult := func(text string) (code int) {
		var got struct {
			Status   string
			ExitCode int `json:"exit_code"`
		}
		if json.Unmarshal([]byte(text), &got) != nil || got.Status != "exited" {
			t.Errorf("unexpected shell result %q", text)
		}
		return got.ExitCode
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body wire.StreamRequest
		if r.URL.Path != "/v1/stream" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("unexpected request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Soma-Protocol", "2")
		w.Header().Set("Content-Type", "application/x-ndjson")
		writeFixtureLine(t, w, `{"stream":"repair"}`)
		call := func(id, name, args string) {
			if _, err := fmt.Fprintf(w, `{"done":true,"message":{"role":"assistant","blocks":[{"type":"tool_call","callId":%q,"name":%q,"args":%s}],"stopReason":"tool_calls"}}`+"\n", id, name, args); err != nil {
				t.Errorf("write fixture response: %v", err)
			}
		}
		msgs := body.Request.Messages
		last := msgs[len(msgs)-1]
		if last.CallID != "" && (len(last.Blocks) == 0 || last.IsError) {
			t.Errorf("tool %s failed: %+v", last.CallID, last.Blocks)
			return
		}
		switch last.CallID {
		case "":
			call("fail", "shell", check)
		case "fail":
			if code := shellResult(last.Blocks[0].Text); code != 1 {
				t.Errorf("initial check exit=%d, want 1", code)
			}
			call("inspect", "read", `{"path":"answer"}`)
		case "inspect":
			var read struct{ Revision string }
			if json.Unmarshal([]byte(last.Blocks[0].Text), &read) != nil || read.Revision == "" {
				t.Error("missing revision")
				return
			}
			call("repair", "edit", fmt.Sprintf(`{"path":"answer","revision":%q,"old":"broken","new":"fixed"}`, read.Revision))
		case "repair":
			call("proof", "shell", check)
		case "proof":
			if code := shellResult(last.Blocks[0].Text); code != 0 {
				t.Errorf("proof exit=%d, want 0", code)
			}
			writeFixtureLine(t, w, `{"done":true,"message":{"role":"assistant","blocks":[{"type":"text","text":"repaired"}],"stopReason":"stop"}}`)
		default:
			t.Errorf("unexpected call ID %q", last.CallID)
		}
	}))
	defer server.Close()
	t.Setenv("SOMA_URL", server.URL)
	t.Setenv("SOMA_TOKEN", "fixture-token")
	t.Setenv("SOMA_MODEL", "fixture-model")
	t.Setenv("SOMA_UPSTREAM", "fixture")
	var out, diag bytes.Buffer
	status := run([]string{"--ephemeral", "--allow-native", "--timeout", "5s", "fix the failing check"}, &out, &diag)
	got, err := os.ReadFile("answer")
	if err != nil || string(got) != "fixed\n" {
		t.Errorf("file=%q err=%v", got, err)
	}
	d := diag.String()
	failed, changed, proved := strings.Index(d, "exit_code=1"), strings.Index(d, `changed="answer"`), strings.Index(d, "exit_code=0")
	ordered := failed >= 0 && failed < changed && changed < proved
	if status != 0 || out.String() != "repaired" || !ordered || !strings.Contains(d, "calls=4") || strings.Contains(d, "fixture-token") {
		t.Fatalf("status=%d stdout=%q stderr=%q", status, out.String(), d)
	}
}
