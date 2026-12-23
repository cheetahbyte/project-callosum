//go:build darwin || linux

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

// A plain terminal launch must offer a complete coding turn without CLI grants.
func TestInteractiveRepairWithoutFlags(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "answer")
	if err := os.WriteFile(path, []byte("broken\n"), 0600); err != nil {
		t.Fatal(err)
	}
	provider := newScripted(t, func(n int, req wire.Request) string {
		last := lastMessage(req)
		if n > 0 && (last.IsError || len(last.Blocks) == 0) {
			t.Error("tool failed", last.CallID)
			return answer("done checking", "")
		}
		switch n {
		case 0:
			offered := map[string]bool{}
			for _, tool := range req.Tools {
				offered[tool.Name] = true
			}
			for _, name := range []string{"read", "edit", "shell"} {
				if !offered[name] {
					t.Errorf("missing default tool %s", name)
					return answer("done checking", "")
				}
			}
			return calls("", callBlock("inspect", "read", `{"path":"answer"}`))
		case 1:
			var read struct{ Revision string }
			if last.CallID != "inspect" || json.Unmarshal([]byte(last.Blocks[0].Text), &read) != nil || read.Revision == "" {
				t.Error("missing read revision")
				return answer("done checking", "")
			}
			return calls("", callBlock("fix", "edit", fmt.Sprintf(`{"path":"answer","revision":%q,"old":"broken","new":"fixed"}`, read.Revision)))
		case 2:
			if last.CallID != "fix" {
				t.Error("missing edit result")
			}
			return calls("", callBlock("verify", "shell", `{"command":"grep -qx fixed answer"}`))
		case 3:
			var check struct {
				ExitCode *int `json:"exit_code"`
			}
			if last.CallID != "verify" || json.Unmarshal([]byte(last.Blocks[0].Text), &check) != nil || check.ExitCode == nil || *check.ExitCode != 0 {
				t.Error("check did not exit successfully")
			}
		default:
			t.Errorf("unexpected request %d", n)
		}
		return answer("done checking", "")
	})
	env := append(provider.env(), "CALLOSUM_HOME="+shortHome(t), "TERM=xterm-256color", "NO_COLOR=1")
	startSessionHost(t, dir, env)
	term := startTTY(t, dir, env)
	term.expect("new > ")
	term.write("fix and test\r")
	term.expect("done checking")
	term.expect("completed · ")
	term.expect(" > ")
	term.write("/quit\r")
	if code := term.exit(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "fixed\n" { //nolint:gosec // Fixed filename in this test’s private temporary directory.
		t.Fatalf("file=%q err=%v", got, err)
	}
	if len(provider.requests()) != 4 {
		t.Fatal("expected read, edit, check and final response")
	}
}
