package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestAssistantChatUsage(t *testing.T) {
	for _, tc := range []struct {
		args []string
		code int
	}{
		{[]string{"chat-show", "--help"}, 0},
		{[]string{"chat-show"}, 2},
		{[]string{"chat-show", " "}, 2},
		{[]string{"chat-show", "id", "extra"}, 2},
		{[]string{"chat-show", "--model", "m", "id"}, 2},
		{[]string{"chat", "--help"}, 0},
		{[]string{"chat", "id"}, 2},
		{[]string{"chat", "id", " "}, 2},
		{[]string{"chat", "--upstream=", "id", "hello"}, 2},
		{[]string{"chat", "--effort=", "id", "hello"}, 2},
		{[]string{"chat", "--model=", "id", "hello"}, 2},
		{[]string{"chat", "--skill=", "id", "hello"}, 2},
		{[]string{"chat", "--skill", "one", "--skill", "two", "id", "hello"}, 2},
		{[]string{"chat", "id", "--model", "m", "hello"}, 2},
		{[]string{"chat", "--private-argument", "id", "hello"}, 2},
	} {
		out, diag, code := assistantRun(t, tc.args...)
		usage := "Usage: callosum assistant " + tc.args[0] + " "
		if code != tc.code || (code == 0 && (!strings.Contains(out, usage) || diag != "")) ||
			(code != 0 && (out != "" || !strings.Contains(diag, usage) || strings.Contains(diag, "private-argument"))) {
			t.Errorf("assistant %q: status %d, stdout %q, stderr %q", tc.args, code, out, diag)
		}
	}
}

func TestAssistantChatUsesSelectedTargetWithoutProviderDefaults(t *testing.T) {
	_ = sessionBinary(t) // Build before the skill fixture replaces HOME.
	workspace(t)
	t.Setenv("CALLOSUM_HOME", shortHome(t))
	gateway := newScripted(t, func(int, wire.Request) string { return answer("reply", "") })
	gateway.setenv(t)
	t.Setenv("SOMA_UPSTREAM", "")
	t.Setenv("SOMA_MODEL", "")
	id := field(t, assistantOK(t, "create", "ada"), "assistant=")
	home := t.TempDir()
	t.Setenv("HOME", home)
	putDesktopSkill(t, home, "review", "---\nname: review\ndescription: Review\n---\nUSER_REVIEW_BODY\n")
	chatFixtureHost(t)
	assistantOK(t, "chat", "--upstream", "alternate", "--model", "other-model", "--effort", "high", "--skill", "review", id, "hello")
	reqs := gateway.requests()
	if len(reqs) != 1 || reqs[0].Model != "other-model" || reqs[0].Thinking != "high" || gateway.lastUpstream() != "alternate" {
		t.Fatal("chat did not reach the selected model and upstream")
	}
	if !strings.Contains(reqs[0].System, "USER_REVIEW_BODY") {
		t.Fatal("standalone CLI dropped the selected skill")
	}
}

func TestAssistantChatShowsPersistentTranscriptAcrossDirectories(t *testing.T) {
	t.Chdir(t.TempDir())
	home := shortHome(t)
	t.Setenv("CALLOSUM_HOME", home)
	gateway := newScripted(t, func(i int, _ wire.Request) string {
		if i == 0 {
			return answer("first reply", "")
		}
		return answer("second reply", "")
	})
	gateway.setenv(t)
	id := field(t, assistantOK(t, "create", "ada"), "assistant=")
	if empty := assistantOK(t, "chat-show", id); empty != `{"version":1,"id":"","turns":[]}`+"\n" {
		t.Fatalf("new transcript: %q", empty)
	}

	chatFixtureHost(t)
	out, diag, code := assistantRun(t, "chat", "--model", "fixture-model", id, "hello")
	if code != 0 || out != "first reply" {
		t.Fatalf("chat: status %d, stdout %q, stderr %q", code, out, diag)
	}
	conv := field(t, diag, "conversation=")
	firstRun := field(t, diag, "run=")
	wantParts(t, diag, "outcome=completed")
	env := append(gateway.env(), "CALLOSUM_HOME="+home)
	dir := t.TempDir()
	startSessionHost(t, dir, env)
	out, diag, code = runChild(t, dir, env, "assistant", "chat", id, "-second message")
	if code != 0 || out != "second reply" {
		t.Fatalf("second chat: status %d, stdout %q, stderr %q", code, out, diag)
	}
	secondRun := field(t, diag, "run=")
	if field(t, diag, "conversation=") != conv || firstRun == secondRun {
		t.Fatalf("second chat did not continue %q with a new run: %s", conv, diag)
	}

	out, diag, code = runChild(t, dir, []string{"CALLOSUM_HOME=" + home}, "assistant", "chat-show", id)
	var view runtime.ConversationView
	if code != 0 || diag != "" || json.Unmarshal([]byte(out), &view) != nil || view.Version != runtime.ReadVersion || view.ID != conv || len(view.Turns) != 2 {
		t.Fatalf("saved transcript: status %d, stdout %q, stderr %q", code, out, diag)
	}
	for i, want := range []struct{ runID, prompt, answer string }{
		{firstRun, "hello", "first reply"},
		{secondRun, "-second message", "second reply"},
	} {
		turn := view.Turns[i]
		if turn.RunID != want.runID || turn.Prompt != want.prompt || turn.Answer != want.answer || turn.Outcome != "completed" {
			t.Fatalf("turn %d: %+v", i, turn)
		}
	}
	reqs := gateway.requests()
	if len(reqs) != 2 {
		t.Fatalf("got %d model requests, want two sends and no requests for reads", len(reqs))
	}
	if reqs[0].Model != "fixture-model" {
		t.Fatalf("first chat used model %q, want fixture-model", reqs[0].Model)
	}
}

func TestAssistantChatFailureReportsOutcome(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", shortHome(t))
	gateway := newScripted(t, func(int, wire.Request) string { return "error:fixture failed" })
	gateway.setenv(t)
	id := field(t, assistantOK(t, "create", "ada"), "assistant=")
	chatFixtureHost(t)
	out, diag, code := assistantRun(t, "chat", id, "hello")
	if code != 1 || out != "" {
		t.Fatalf("failed chat: status %d, stdout %q, stderr %q", code, out, diag)
	}
	wantParts(t, diag, "conversation=", "run=", "outcome=failed", "callosum:")
	out, diag, code = assistantRun(t, "chat-show", "unknown-assistant")
	if code != 1 || out != "" || !strings.Contains(diag, "callosum:") {
		t.Fatalf("unknown assistant: status %d, stdout %q, stderr %q", code, out, diag)
	}
}

func TestAssistantChatStreamsBeforeInterrupt(t *testing.T) {
	dir, home := t.TempDir(), shortHome(t)
	t.Setenv("CALLOSUM_HOME", home)
	id := field(t, assistantOK(t, "create", "ada"), "assistant=")
	gateway := newAbortingGateway(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^$", "--", "assistant", "chat", id, "hello") //nolint:gosec // Re-executes this test binary with fixture arguments only.
	cmd.Dir = dir
	cmd.Env = append(gateway.env(), "CALLOSUM_TEST_CHILD=1", "CALLOSUM_HOME="+home)
	var diag bytes.Buffer
	startSessionHost(t, dir, cmd.Env)
	cmd.Stderr = &diag
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	streamed := make([]byte, len("par"))
	_, readErr := io.ReadFull(stdout, streamed)
	if readErr != nil || string(streamed) != "par" {
		cancel()
		_ = cmd.Wait()
		t.Fatalf("before cancellation: streamed %q: %v; stderr %q", streamed, readErr, &diag)
	}
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		cancel()
		_ = cmd.Wait()
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, stdout)
	var exit *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 130 {
		t.Fatalf("cancelled chat: %v, stderr %q", err, &diag)
	}
	wantParts(t, diag.String(), "conversation=", "run=", "outcome=cancelled")
}

func chatFixtureHost(t *testing.T) {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	startSessionHost(t, dir, os.Environ())
}
