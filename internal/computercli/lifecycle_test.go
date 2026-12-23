//go:build darwin || linux

package computercli

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/background"
)

func TestServiceRoutesLifecycleWithoutLeakingSetup(t *testing.T) {
	previous := manageBackground
	t.Cleanup(func() { manageBackground = previous })
	var calls int
	var got background.Job
	var action string
	manageBackground = func(_ context.Context, verb string, job background.Job) (background.Status, error) {
		calls++
		got = job
		action = verb
		if verb == "restart" {
			return background.Status{}, errors.New("test restart failed")
		}
		return background.Status{Label: "fixture-" + job.Role, Installed: verb != "uninstall", Running: verb != "uninstall" && verb != "stop"}, nil
	}
	state := filepath.Join(shortTempDir(t), "my hub")
	out, diag, code := call(t, "", "runtime", "install", "--listen", "127.0.0.1:7777", "--state", state)
	if code != 0 || diag != "" || calls != 1 || action != "install" || got.Role != "hub" || !slices.Equal(got.Args, []string{"computer", "hub", "serve", "--state", state, "--listen", "127.0.0.1:7777"}) || strings.Contains(out, state) {
		t.Fatalf("install: %+v %s %s", got, out, diag)
	}
	for _, role := range []string{"runtime", "computer"} {
		want := "hub"
		if role == "computer" {
			want = "connector"
		}
		for _, verb := range []string{"status", "stop", "start", "restart", "uninstall"} {
			before := calls
			out, diag, code = call(t, "", role, verb)
			if calls != before+1 || got.Role != want || action != verb || len(got.Args) != 0 {
				t.Fatalf("wrong service %s %s: %+v", role, verb, got)
			}
			if verb == "restart" {
				if code != 1 || out != "" || !strings.Contains(diag, "test restart failed") {
					t.Fatal("restart failure was not surfaced")
				}
				continue
			}
			var status background.Status
			if code != 0 || diag != "" || json.Unmarshal([]byte(out), &status) != nil || status.Label != "fixture-"+want || status.Installed != (verb != "uninstall") || status.Running != (verb == "start" || verb == "status") {
				t.Fatalf("%s %s: %d %q %q", role, verb, code, out, diag)
			}
		}
	}
	before := calls
	out, diag, code = call(t, "", "computer", "restart", "secret-sentinel")
	if code != 2 || calls != before || strings.Contains(out+diag, "secret-sentinel") {
		t.Fatal("unexpected argument reached service manager or logs")
	}
}
