package main

import (
	"strings"
	"testing"
)

func TestAssistantRemoveCLI(t *testing.T) {
	dir, home := workspace(t)
	env := []string{"CALLOSUM_HOME=" + home}
	call := func(wantCode int, args ...string) (string, string) {
		t.Helper()
		out, diag, code := runChild(t, dir, env, args...)
		if code != wantCode {
			t.Fatalf("%v: status %d, stdout %q, stderr %q", args, code, out, diag)
		}
		return out, diag
	}
	call(2, "assistant", "remove")
	created, _ := call(0, "assistant", "create", "reviewer")
	id := field(t, created, "assistant=")
	assigned, _ := call(0, "assistant", "assign", "reviewer", "Review changes")
	resp := field(t, assigned, "responsibility=")
	out, diag := call(1, "assistant", "remove", "reviewer")
	if out != "" || !strings.Contains(diag, "assistant end "+resp) {
		t.Fatalf("blocked removal: stdout %q stderr %q", out, diag)
	}
	call(0, "assistant", "end", resp)
	out, diag = call(0, "assistant", "remove", "--", "reviewer")
	if out != "archived="+id+" name=\"reviewer\"\n" || diag != "" {
		t.Fatalf("removed: stdout %q stderr %q", out, diag)
	}
	out, _ = call(0, "read", "assistants")
	if out != "{\"version\":1,\"assistants\":[]}\n" {
		t.Fatalf("active list: %q", out)
	}
	call(1, "assistant", "remove", "reviewer")
}
