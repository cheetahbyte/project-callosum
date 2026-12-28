// Package main implements the Callosum command-line interface.
package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestDurableFailureRemainsVisible(t *testing.T) {
	t.Chdir(t.TempDir())
	home := shortHome(t)
	t.Setenv("CALLOSUM_HOME", home)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Soma-Protocol", "2")
		w.Header().Set("Content-Type", "application/x-ndjson")
		writeFixtureLine(t, w, `{"stream":"broken"}`)
		writeFixtureLine(t, w, `{"delta":{"kind":"text","text":"partial"}}`)
	}))
	defer server.Close()
	t.Setenv("SOMA_URL", server.URL)
	t.Setenv("SOMA_MODEL", "test-model")
	t.Setenv("SOMA_UPSTREAM", "fixture")
	t.Setenv("SOMA_TOKEN", "fixture-token")
	startCurrentWorkspaceHost(t)
	var out, diag bytes.Buffer
	if code := run([]string{"test failure"}, &out, &diag); code != 1 || out.String() != "partial" {
		t.Fatalf("status=%d stdout=%q diag=%q", code, out.String(), diag.String())
	}
	_, rest, ok := strings.Cut(diag.String(), "conversation=")
	if !ok {
		t.Fatalf("no ID: %q", diag.String())
	}
	id := strings.Fields(rest)[0]
	t.Setenv("SOMA_TOKEN", "")
	out.Reset()
	if code := run([]string{"resume", id}, &out, &diag); code != 0 || !strings.Contains(out.String(), "failed") || !strings.Contains(out.String(), "partial") {
		t.Fatalf("status=%d transcript=%q diag=%q", code, out.String(), diag.String())
	}
}

// TestConversationProcess re-executes the test binary; TestMain runs the
// command in the child.
func TestConversationProcess(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(shortHome(t), "data")
	var requests = make(chan wire.StreamRequest, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/upstreams" {
			http.NotFound(w, r)
			return
		}
		var req wire.StreamRequest
		if r.URL.Path != "/v1/stream" || json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Error("unexpected request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case requests <- req:
		default:
			t.Error("too many requests")
		}
		w.Header().Set("Soma-Protocol", "2")
		w.Header().Set("Content-Type", "application/x-ndjson")
		writeFixtureLine(t, w, `{"stream":"cli-test"}`)
		writeFixtureLine(t, w, `{"done":true,"message":{"role":"assistant","blocks":[{"type":"text","text":"ack"}],"stopReason":"stop"}}`)
	}))
	defer srv.Close()
	cli := func(online bool, args ...string) (string, string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), os.Args[0], append([]string{"-test.run=^TestConversationProcess$", "--"}, args...)...) //nolint:gosec // Re-executes this test binary with fixture arguments only.
		cmd.Dir = dir
		cmd.Env = []string{"CALLOSUM_TEST_CHILD=1", "CALLOSUM_HOME=" + home, "GORACE=atexit_sleep_ms=0"}
		if online {
			cmd.Env = append(cmd.Env, "SOMA_URL="+srv.URL, "SOMA_TOKEN=fixture-token", "SOMA_UPSTREAM=fixture", "SOMA_MODEL=test-model")
		}
		var out, diag bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &diag
		if err := cmd.Run(); err != nil {
			t.Fatalf("%v: %v: %s", args, err, diag.String())
		}
		return out.String(), diag.String()
	}
	cli(true, "--ephemeral", "do not retain")
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatal("ephemeral accessed history")
	}
	startSessionHost(t, dir, []string{"CALLOSUM_HOME=" + home, "SOMA_URL=" + srv.URL, "SOMA_TOKEN=fixture-token", "SOMA_UPSTREAM=fixture", "SOMA_MODEL=test-model"})
	out, diag := cli(true, "remember café")
	_, rest, ok := strings.Cut(diag, "conversation=")
	if !ok || out != "ack" {
		t.Fatalf("stdout=%q diagnostics=%q", out, diag)
	}
	id := strings.Fields(rest)[0]
	list, _ := cli(false, "resume")
	transcript, _ := cli(false, "resume", id)
	if !strings.Contains(list, id) || !strings.Contains(transcript, "remember café") || !strings.Contains(transcript, "ack") || strings.Contains(transcript, "do not retain") {
		t.Fatalf("list=%q transcript=%q", list, transcript)
	}
	cli(true, "resume", id, "follow-up")
	if len(requests) != 3 {
		t.Fatalf("got %d requests", len(requests))
	}
	<-requests
	<-requests
	msgs := (<-requests).Request.Messages
	if len(msgs) != 3 || msgs[0].Text() != "remember café" || msgs[1].Text() != "ack" || msgs[2].Text() != "follow-up" {
		t.Fatalf("wrong context: %+v", msgs)
	}
}
