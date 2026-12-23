//go:build darwin || linux

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// liveRun starts a prompt whose shell command prints a line and waits for the
// file "go", and returns its stderr lines as they arrive.
func liveRun(t *testing.T, dir, home string, extra ...string) (*exec.Cmd, <-chan string) {
	t.Helper()
	command := `echo sentinel-output; echo PASSWORD=sentinel-secret; while [ ! -e go ]; do sleep 0.02; done`
	p := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(usagePresent, shellBlock("s1", command, 60))
		}
		return answer("done", usagePresent)
	})
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^$", "--", "build it") //nolint:gosec // Re-executes this test binary with fixture arguments only.
	cmd.Dir = dir
	cmd.Env = append(append(p.env(), "CALLOSUM_TEST_CHILD=1", "GORACE=atexit_sleep_ms=0", "CALLOSUM_HOME="+home), extra...)
	startSessionHost(t, dir, cmd.Env)
	diag, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := make(chan string, 1024)
	go func() {
		defer close(lines)
		for s := bufio.NewScanner(diag); s.Scan(); {
			lines <- s.Text()
		}
	}()
	return cmd, lines
}

func operationOf(line string) *activityOperation {
	data, ok := strings.CutPrefix(line, "activity ")
	var v activityView
	if !ok || json.Unmarshal([]byte(data), &v) != nil {
		return nil
	}
	return v.Operation
}

func wantNoneSaved(t *testing.T, home string, texts ...string) {
	t.Helper()
	files := 0
	err := filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&fs.ModeSocket != 0 {
			return err
		}
		files++
		data, err := os.ReadFile(path) //nolint:gosec // A file of this test's data directory.
		for _, text := range texts {
			if strings.Contains(string(data), text) {
				t.Errorf("%s holds %q", path, text)
			}
		}
		return err
	})
	if err != nil || files == 0 {
		t.Errorf("read %d saved files: %v", files, err)
	}
}

func TestActivityReachesTheClientThatAskedWhileTheCommandRuns(t *testing.T) {
	for _, interrupt := range []bool{false, true} {
		t.Run(fmt.Sprintf("interrupt=%t", interrupt), func(t *testing.T) {
			dir, home := workspace(t)
			cmd, lines := liveRun(t, dir, home, activityEnv+"=stderr")
			var ordinary []string
			var last *activityOperation
			usage, released := false, false
			for line := range lines {
				if !strings.HasPrefix(line, "activity ") {
					ordinary = append(ordinary, line)
					continue
				}
				if strings.Contains(line, "sentinel-secret") {
					t.Errorf("secret in preview %s", line)
				}
				usage = usage || strings.Contains(line, `"requests":1,"usage":{"input":12,"output":3,"cache_read":4,"cache_write":1}`)
				op := operationOf(line)
				if op == nil {
					continue
				}
				last = op
				if released || !strings.Contains(op.Stdout, "sentinel-output") {
					continue
				}
				released = true
				if op.Phase != "running" || !strings.Contains(op.Command, "echo sentinel-output") {
					t.Errorf("live preview %+v", op)
				}
				if interrupt {
					if err := cmd.Process.Signal(os.Interrupt); err != nil {
						t.Error(err)
					}
				} else {
					writeFile(t, filepath.Join(dir, "go"), "")
				}
			}
			_ = cmd.Wait() // the exit status is checked below
			outcome, code := "ok", 0
			if interrupt {
				outcome, code = "cancelled", 130
			}
			if last == nil || last.Phase != "finished" || last.Outcome != outcome || cmd.ProcessState.ExitCode() != code || !usage {
				t.Errorf("last preview %+v, status %d, usage seen %t", last, cmd.ProcessState.ExitCode(), usage)
			}
			if s := strings.Join(ordinary, "\n"); strings.Contains(s, "sentinel") {
				t.Errorf("ordinary diagnostics hold a preview:\n%s", s)
			}
			wantNoneSaved(t, home, "sentinel")
		})
	}
}

func TestActivityIsAbsentFromOrdinaryDiagnostics(t *testing.T) {
	dir, home := workspace(t)
	writeFile(t, filepath.Join(dir, "go"), "")
	cmd, lines := liveRun(t, dir, home)
	for line := range lines {
		if strings.HasPrefix(line, "activity ") || strings.Contains(line, "sentinel") {
			t.Errorf("unrequested preview %q", line)
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Error(err)
	}
}

func TestActivityLineNamesTheActionOnlyWhenKnown(t *testing.T) {
	for action, want := range map[string]string{
		"click": `"tool":"computer_desktop","action":"click","phase":"started"`,
		"":      `"tool":"computer_desktop","phase":"started"`,
	} {
		var out strings.Builder
		op := &inference.OperationActivity{ToolInfo: inference.ToolInfo{Name: "computer_desktop", Phase: inference.ToolStarted}, Action: action}
		writeActivity(&out, runtime.Event{Progress: inference.Event{Kind: inference.EventActivity, Activity: &inference.Activity{Operation: op}}})
		if !strings.Contains(out.String(), want) {
			t.Errorf("action %q: %s", action, out.String())
		}
	}
}
