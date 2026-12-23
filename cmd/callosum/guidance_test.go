package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

const guidanceSentinel = "guidance-rule-8c41"

// guidanceRequests runs args in the current workspace against a gateway
// that answers "done" and returns its requests, stderr and status.
func guidanceRequests(t *testing.T, args ...string) (reqs []wire.Request, diag string, code int) {
	t.Helper()
	p := newScripted(t, func(int, wire.Request) string { return answer("done", "") })
	p.setenv(t)
	if !slices.Contains(args, "--ephemeral") {
		startCurrentWorkspaceHost(t)
	}
	diag, code = runQuiet(args...)
	return p.requests(), diag, code
}

// runQuiet runs args with a timeout and returns stderr and the status.
func runQuiet(args ...string) (diag string, code int) {
	var out, errOut bytes.Buffer
	code = run(append([]string{"--timeout", "5s"}, args...), &out, &errOut)
	return errOut.String(), code
}

// filesContaining returns the files under dir whose bytes contain s.
func filesContaining(t *testing.T, dir, s string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&fs.ModeSocket != 0 {
			return err
		}
		b, err := os.ReadFile(path) //nolint:gosec // Scans the test's own data directory.
		if err == nil && bytes.Contains(b, []byte(s)) {
			found = append(found, path)
		}
		return err
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return found
}

func TestAgentRunsSendRootGuidanceAsUntrustedSystemPrompt(t *testing.T) {
	content := "Prefer tabs. " + guidanceSentinel + "\n"
	loaded := fmt.Sprintf("project_guidance=loaded path=AGENTS.md bytes=%d sha256=%s trust=untrusted\n", len(content), sha(content))
	{
		for _, ephemeral := range []bool{true, false} {
			t.Run(fmt.Sprintf("ephemeral=%t", ephemeral), func(t *testing.T) {
				dir, home := workspace(t)
				writeFile(t, "AGENTS.md", content)
				args := []string{"go"}
				if ephemeral {
					args = append([]string{"--ephemeral"}, args...)
				}
				reqs, diag, code := guidanceRequests(t, args...)
				if code != 0 || len(reqs) != 1 {
					t.Fatalf("status %d, %d requests: %s", code, len(reqs), diag)
				}
				if sys := reqs[0].System; !strings.Contains(sys, guidanceSentinel) || !strings.Contains(sys, "untrusted project guidance") {
					t.Errorf("system prompt %q lacks the labeled guidance", sys)
				}
				if strings.Count(diag, loaded) != 1 {
					t.Errorf("stderr %q lacks one %q", diag, loaded)
				}
				if strings.Contains(diag, guidanceSentinel) {
					t.Errorf("stderr shows the guidance text: %q", diag)
				}
				if ephemeral {
					if _, err := os.Stat(home); !os.IsNotExist(err) {
						t.Errorf("ephemeral run created %s: %v", home, err)
					}
					return
				}
				history := strings.Join(workLines(t, dir, home, field(t, diag, "run=")), "\n")
				if strings.Contains(history, guidanceSentinel) {
					t.Errorf("work history shows the guidance: %s", history)
				}
				if found := filesContaining(t, home, guidanceSentinel); len(found) > 0 {
					t.Errorf("guidance stored in %v", found)
				}
			})
		}
	}
}

// TestAskAndFollowUpSendNoGuidance: during a live agent run, a side
// question and a follow-up are text-only runs that send and report no
// guidance, while the live run sent it.
func TestAskAndFollowUpSendNoGuidance(t *testing.T) {
	dir, home := workspace(t)
	writeFile(t, "AGENTS.md", guidanceSentinel+"\n")
	g, p := gatedProvider(t, false)
	env := append(p.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, env)
	primary := spawn(t, dir, env, primaryTask)
	line := primary.await(t, "conversation=")
	conv, runID := field(t, line, "conversation="), field(t, line, "run=")
	primary.until(t, g.arrived)
	for _, args := range [][]string{{"ask", runID, sideQuestion}, {"resume", conv, "FOLLOW-UP"}} {
		_, diag, code := runChild(t, dir, env, args...)
		if code != 0 || strings.Contains(diag, "project_guidance") {
			t.Errorf("%v: status %d, stderr reports guidance:\n%s", args, code, diag)
		}
	}
	g.open()
	if _, pdiag, code := primary.wait(t); code != 0 || !strings.Contains(pdiag, "project_guidance=loaded") {
		t.Fatalf("primary: status %d:\n%s", code, pdiag)
	}
	for _, text := range []string{sideQuestion, "FOLLOW-UP"} {
		reqs := requestsWith(p.requests(), text)
		if len(reqs) != 1 || !noGuidance(reqs[0]) || len(reqs[0].Tools) != 0 {
			t.Errorf("%s: %d requests, want one without guidance or tools: %+v", text, len(reqs), reqs)
		}
	}
	// The live run sent the first request; the follow-up's snapshot also
	// names its objective.
	if prim := p.requests()[0]; lastMessage(prim).Text() != primaryTask || !strings.Contains(prim.System, guidanceSentinel) {
		t.Errorf("the live run did not send its guidance")
	}
}

func TestGuidanceSkipsAreVisibleAndRunsContinue(t *testing.T) {
	cases := map[string]struct {
		setup func(t *testing.T, dir string)
		want  string
	}{
		"parent only": {func(t *testing.T, dir string) {
			t.Helper()
			writeFile(t, filepath.Join(dir, "AGENTS.md"), guidanceSentinel)
			sub := filepath.Join(dir, "sub")
			if err := os.Mkdir(sub, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Chdir(sub)
		}, "absent"},
		"symlink escape": {func(t *testing.T, dir string) {
			t.Helper()
			outside := filepath.Join(t.TempDir(), "AGENTS.md")
			writeFile(t, outside, guidanceSentinel)
			if err := os.Symlink(outside, filepath.Join(dir, "AGENTS.md")); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
		}, "outside"},
		"too large": {func(t *testing.T, dir string) {
			t.Helper()
			writeFile(t, filepath.Join(dir, "AGENTS.md"), guidanceSentinel+strings.Repeat("a", 32<<10))
		}, "too_large"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir, _ := workspace(t)
			tc.setup(t, dir)
			reqs, diag, code := guidanceRequests(t, "--ephemeral", "go")
			if code != 0 || len(reqs) != 1 {
				t.Fatalf("status %d, %d requests: %s", code, len(reqs), diag)
			}
			if want := "project_guidance=skipped path=AGENTS.md reason=" + tc.want + "\n"; !strings.Contains(diag, want) {
				t.Errorf("stderr %q lacks %q", diag, want)
			}
			if reqs[0].System != "" {
				t.Errorf("system %q, want none", reqs[0].System)
			}
		})
	}
}

func TestContinuationSendsCurrentGuidanceOnce(t *testing.T) {
	workspace(t)
	writeFile(t, "AGENTS.md", "old "+guidanceSentinel+"\n")
	p := newScripted(t, func(int, wire.Request) string { return answer("done", "") })
	p.setenv(t)
	startCurrentWorkspaceHost(t)
	diag, code := runQuiet("--retain-context", "first")
	if code != 0 {
		t.Fatalf("status %d: %s", code, diag)
	}
	writeFile(t, "AGENTS.md", "new "+guidanceSentinel+"\n")

	diag, code = runQuiet("resume", field(t, diag, "conversation="), "second")
	reqs := p.requests()[1:]
	if code != 0 || len(reqs) != 1 {
		t.Fatalf("status %d, %d requests: %s", code, len(reqs), diag)
	}
	sys := reqs[0].System
	if strings.Count(sys, guidanceSentinel) != 1 || !strings.Contains(sys, "new "+guidanceSentinel) {
		t.Errorf("system %q, want only the current guidance once", sys)
	}
	for _, m := range reqs[0].Messages {
		for _, b := range m.Blocks {
			if strings.Contains(b.Text, guidanceSentinel) {
				t.Errorf("earlier guidance replayed in a %s message", m.Role)
			}
		}
	}
}

func TestGuidanceOverContextLimitIsRefusedBeforeSending(t *testing.T) {
	workspace(t)
	writeFile(t, "AGENTS.md", strings.Repeat("g", 2000))
	reqs, diag, code := guidanceRequests(t, "--max-context-bytes", "1000", "go")
	if code != 1 || len(reqs) != 0 {
		t.Fatalf("status %d, %d requests, want 1 and none sent: %s", code, len(reqs), diag)
	}
	for _, want := range []string{"project_guidance=loaded", "over the context limit of 1000 bytes", "2000 bytes of project guidance", "nothing was sent"} {
		if !strings.Contains(diag, want) {
			t.Errorf("stderr %q lacks %q", diag, want)
		}
	}
}

// noGuidance reports whether req carries guidance in neither its system
// prompt nor any message.
func noGuidance(req wire.Request) bool {
	if req.System != "" {
		return false
	}
	for _, m := range req.Messages {
		for _, b := range m.Blocks {
			if strings.Contains(b.Text, guidanceSentinel) {
				return false
			}
		}
	}
	return true
}

func TestDelegatedChildrenReceiveNoGuidance(t *testing.T) {
	dir, home := workspace(t)
	writeFile(t, "AGENTS.md", "Prefer tabs. "+guidanceSentinel+"\n")
	p := newScripted(t, func(_ int, req wire.Request) string {
		switch {
		case from(req, "CHILD-"):
			return answer("child done", "")
		case replies(req) == 0:
			return calls("",
				delegateBlock("d1", map[string]any{"brief": "CHILD-ONE"}),
				delegateBlock("d2", map[string]any{"brief": "CHILD-TWO"}))
		case hasNotice(req, ""):
			return answer("root done", "")
		}
		return answer("waiting", "")
	})
	env := append(p.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, env)
	_, diag, code := runChild(t, dir, env, rootTask)
	if code != 0 {
		t.Fatalf("root: status %d:\n%s", code, diag)
	}
	for _, r := range requestsFrom(p, rootTask) {
		if strings.Count(r.System, guidanceSentinel) != 1 {
			t.Errorf("root system %q, want the guidance once", r.System)
		}
	}
	for _, marker := range []string{"CHILD-ONE", "CHILD-TWO"} {
		reqs := requestsFrom(p, marker)
		if len(reqs) == 0 {
			t.Fatalf("%s sent no request", marker)
		}
		for _, r := range reqs {
			// The runtime supplies the role, not the workspace's AGENTS.md.
			const role = "Your delegation role is worker. You cannot delegate."
			if r.System != role {
				t.Errorf("%s system %q, want only the worker role", marker, r.System)
			}
			r.System = ""
			if !noGuidance(r) {
				t.Errorf("%s received project guidance in its messages", marker)
			}
		}
	}
	if n := strings.Count(diag, "project_guidance="); n != 1 {
		t.Errorf("stderr reports guidance %d times, want once for the root:\n%s", n, diag)
	}
}
