package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestCodingSessionCLIStartsNamedChatsAndResumesOnTheirCheckout(t *testing.T) {
	dir, _ := workspace(t)
	home := shortHome(t)
	head := fixtureRepo(t, dir)
	readEnv := []string{"CALLOSUM_HOME=" + home, "PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
	if _, diag, code := runChild(t, dir, readEnv, "project", "create", "sample"); code != 0 {
		t.Fatalf("create project: status %d: %s", code, diag)
	}
	model := newScripted(t, func(n int, _ wire.Request) string {
		if n == 2 {
			return calls("", callBlock("write", "write", `{"path":"resumed.txt","content":"first checkout only"}`))
		}
		return answer("done", "")
	})
	env := append(append([]string(nil), readEnv...), model.env()...)
	startSessionHost(t, dir, env)
	ids := map[string]string{}
	acceptedPaths := map[string]string{}
	for _, tc := range []struct{ branch, prompt string }{{"one", "resume"}, {"two", "Start two"}} {
		branch := tc.branch
		out, diag, code := runChild(t, dir, env, "--name", branch+" chat", "--worktree", "--branch", branch, "--revision", head,
			"--machine", "local", "--upstream", "selected", "--model", "other-model", "--effort", "high", "--", tc.prompt)
		if code != 0 || out != "done" {
			t.Fatalf("new chat %s: status %d stdout %q stderr %q", branch, code, out, diag)
		}
		line := lineFor(t, strings.Split(diag, "\n"), "conversation=", " run=")
		ids[branch] = field(t, line, "conversation=")
		encoded := field(t, line, "checkout_b64=")
		checkout, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(checkout) == 0 || base64.StdEncoding.EncodeToString(checkout) != encoded {
			t.Fatalf("new chat %s: invalid checkout encoding in %q", branch, line)
		}
		acceptedPaths[branch] = string(checkout)
	}
	out, diag, code := runChild(t, dir, readEnv, "read", "threads")
	var sidebar runtime.ThreadsView
	if code != 0 || diag != "" || json.Unmarshal([]byte(out), &sidebar) != nil || len(sidebar.Threads) != 2 {
		t.Fatalf("sidebar: status %d stdout %q stderr %q", code, out, diag)
	}
	paths := map[string]string{}
	for _, thread := range sidebar.Threads {
		branch := strings.TrimSuffix(thread.Title, " chat")
		if ids[branch] == "" || ids[branch] != thread.ID || thread.Title != branch+" chat" || thread.State != "completed" || thread.Workspace != acceptedPaths[branch] {
			t.Fatalf("unexpected sidebar entry: %+v", thread)
		}
		cmd := exec.CommandContext(t.Context(), "git", "-C", thread.Workspace, "branch", "--show-current") //nolint:gosec // Fixture checkout from the CLI sidebar.
		if got, err := cmd.Output(); err != nil || strings.TrimSpace(string(got)) != branch {
			t.Fatalf("checkout %s: branch %q, err %v; want %s", thread.Workspace, got, err, branch)
		}
		paths[branch] = thread.Workspace
	}
	if paths["one"] == paths["two"] || paths["one"] == "" || paths["two"] == "" {
		t.Fatalf("want two distinct checkouts, got %v", paths)
	}
	out, diag, code = runChild(t, paths["one"], env, "resume", ids["one"], "Continue one")
	if code != 0 || out != "done" || field(t, diag, "conversation=") != ids["one"] || strings.Contains(diag, "checkout_b64=") {
		t.Fatalf("resume: status %d stdout %q stderr %q", code, out, diag)
	}
	if data, err := os.ReadFile(filepath.Join(paths["one"], "resumed.txt")); err != nil || string(data) != "first checkout only" {
		t.Fatalf("resumed tool result: %q, %v", data, err)
	}
	for _, other := range []string{dir, paths["two"]} {
		if _, err := os.Stat(filepath.Join(other, "resumed.txt")); !os.IsNotExist(err) {
			t.Errorf("resume touched %s: %v", other, err)
		}
	}
	reqs := model.requests()
	if len(reqs) != 4 {
		t.Fatalf("got %d model requests, want 4", len(reqs))
	}
	for i, req := range reqs {
		if req.Model != "other-model" || req.Thinking != "high" {
			t.Errorf("request %d lost model settings: model %q effort %q", i, req.Model, req.Thinking)
		}
	}
	if model.lastUpstream() != "selected" || len(reqs[2].Messages) != 3 || reqs[2].Messages[0].Text() != "resume" || reqs[2].Messages[2].Text() != "Continue one" {
		t.Errorf("resume lost upstream or transcript: %q, %+v", model.lastUpstream(), reqs[2].Messages)
	}
}

func TestCodingSessionCLIRefusesUnavailableMachine(t *testing.T) {
	dir, _ := workspace(t)
	home := shortHome(t)
	model := newScripted(t, func(_ int, _ wire.Request) string { return answer("unexpected local fallback", "") })
	env := append(model.env(), "CALLOSUM_HOME="+home, "HOME="+t.TempDir())
	startSessionHost(t, dir, env)
	out, diag, code := runChild(t, dir, env, "--machine", "testing", "--", "Start remote work")
	if code == 0 || out != "" || !strings.Contains(diag, "no testing machine preference is set") || strings.Contains(diag, "conversation=") || len(model.requests()) != 0 {
		t.Fatalf("unavailable machine: status %d stdout %q stderr %q requests %d", code, out, diag, len(model.requests()))
	}
}
