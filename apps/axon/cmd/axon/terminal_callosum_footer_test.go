package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

func (c *conversation) footer(segments ...string) string {
	c.t.Helper()
	line := make(chan string, 1)
	c.s.notes <- terminalapi.Notification{ApplyReply: func() {
		c.ui.segments = segments
		line <- plainText([]string{c.ui.statusLine(160)})
	}}
	return callosumReceive(c.t, line, "footer")
}

func (c *conversation) awaitFooter(want string, segments ...string) {
	c.t.Helper()
	c.await("footer "+want, func(shownView) bool { return strings.Contains(c.footer(segments...), want) })
}

func openCallosumFooter(t *testing.T, h *callosumHost, s *callosumSession, resume string) *conversation {
	t.Helper()
	t.Setenv("AXON_HOME", t.TempDir())
	target := sessionTarget{dir: h.workspace, callosum: true, resume: resume}
	hello, err := s.hello(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	return converse(t, &memorySession{notes: s.notes}, s, target, hello.State)
}

func mcpAttached(cursor uint64, name string) client.Frame {
	return childFrame(cursor, client.Diagnostic{Kind: "mcp_attached", Name: name})
}

func setHostContext(h *callosumHost, usage *client.ContextUsage) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.context = usage
}

func TestCallosumFooterFollowsEachTurn(t *testing.T) {
	h, s := startCallosumSession(t)
	h.models = []client.Model{{Upstream: "demo", ID: "m", Window: 80000}}
	c := openCallosumFooter(t, h, s, "")
	if got := c.footer("context", "mcp"); strings.Contains(got, "token") || strings.Contains(got, "%") || strings.Contains(got, "mcp") {
		t.Fatalf("a new session claims values: %q", got)
	}
	setHostContext(h, &client.ContextUsage{Bytes: 999999, Limit: 1000000, LastRequest: &client.ContextRequest{Input: 5000, CacheRead: 14000, CacheWrite: 1000}})
	c.say("one")
	c.expectStart(h, "one")
	h.frames <- mcpAttached(1, "docs")
	h.frames <- mcpAttached(2, "notes")
	h.frames <- completed(3)
	c.awaitFooter("20k tokens · 25% of 80k · mcp 2", "context", "mcp")
	if got := c.footer("mcp"); strings.Contains(got, "/") {
		t.Fatalf("the footer claims connections: %q", got)
	}

	setHostContext(h, nil)
	c.say("two")
	c.expectStart(h, "two")
	h.frames <- completed(1)
	c.await("unknown values to disappear", func(shownView) bool {
		got := c.footer("context", "mcp")
		return !strings.Contains(got, "token") && !strings.Contains(got, "mcp")
	})
}

func TestCallosumFooterRestoresContextOnResume(t *testing.T) {
	h, s := startCallosumSession(t)
	h.models = []client.Model{{Upstream: "demo", ID: "m", Window: 1000}}
	h.latest = client.Snapshot{RunID: "old", ConversationID: "conv", Upstream: "demo", Model: "m", Status: client.StatusEnded}
	setHostContext(h, &client.ContextUsage{LastRequest: &client.ContextRequest{Input: 900}})
	c := openCallosumFooter(t, h, s, "conv")
	c.awaitFooter("900 tokens · 90% of 1.0k", "context")
}

func TestCallosumFooterHidesServersAfterAGap(t *testing.T) {
	h, s := startCallosumSession(t)
	c := openCallosumFooter(t, h, s, "")
	setHostContext(h, &client.ContextUsage{LastRequest: &client.ContextRequest{Input: 42}})
	c.say("one")
	c.expectStart(h, "one")
	h.frames <- mcpAttached(1, "docs")
	h.frames <- snapshotFrame(5)
	h.frames <- completed(6)
	c.awaitFooter("42", "context")
	if got := c.footer("mcp"); strings.Contains(got, "mcp") {
		t.Fatalf("an incomplete server count is shown: %q", got)
	}
}

func TestCallosumFooterShowsTheLocalCheckout(t *testing.T) {
	h, s := startCallosumSession(t)
	t.Setenv("HOME", filepath.Dir(h.workspace))
	git := exec.Command("git", "init", "-q", "-b", "first", h.workspace)
	if out, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	c := openCallosumFooter(t, h, s, "")
	if got := c.footer("cwd", "git"); !strings.Contains(got, "~/"+filepath.Base(h.workspace)) {
		t.Fatalf("footer = %q", got)
	}
	if err := os.WriteFile(filepath.Join(h.workspace, "new.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c.press(tui.Key{Focus: true})
	c.awaitFooter("first ?1", "cwd", "git")
}
