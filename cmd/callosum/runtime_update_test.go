//go:build darwin || linux

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

func TestLocalHostReplacesItselfAfterJob(t *testing.T) {
	dir, env := inCheckout(t)
	bin := filepath.Join(t.TempDir(), "callosum")
	b, err := os.ReadFile(sessionBinary(t))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(bin, b, 0700); err != nil { //nolint:gosec // G306: the test runs this private copy.
		t.Fatal(err)
	}
	next := bin + ".new"
	build := exec.CommandContext(t.Context(), "go", "build", "-ldflags=-s -w", "-o", next, ".") //nolint:gosec // G204: fixed Go package and test-owned output.
	build.Dir = built.source
	if out, buildErr := build.CombinedOutput(); buildErr != nil {
		t.Fatalf("%v %s", buildErr, out)
	}
	path, err := socketPath(hostRuntime(), "")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), bin, "host", "serve") //nolint:gosec // G204: test-owned copy of the just-built CLI.
	cmd.Dir, cmd.Env = dir, env
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Signal(os.Interrupt); _ = cmd.Wait() }()
	c := client.New(path)
	defer c.CloseIdleConnections()
	await := func(phase string, want func(wire.HostInfo) bool) wire.HostInfo {
		t.Helper()
		var got wire.HostInfo
		for until := time.Now().Add(12 * time.Second); time.Now().Before(until); time.Sleep(50 * time.Millisecond) {
			var readErr error
			got, readErr = c.Host(t.Context())
			if readErr == nil && want(got) {
				return got
			}
		}
		t.Fatalf("%s: last status %+v", phase, got)
		return wire.HostInfo{}
	}
	first := await("first instance", func(info wire.HostInfo) bool { return info.InstanceID != "" })
	job, err := c.StartJob(t.Context(), wire.StartJobRequest{RequestID: "build", Command: []string{"/bin/sh", "-c", "while [ ! -f release ]; do /bin/sleep .05; done; echo completed"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(next, bin); err != nil {
		t.Fatal(err)
	}
	pending := await("pending while job runs", func(info wire.HostInfo) bool { return info.UpdatePending })
	if pending.InstanceID != first.InstanceID {
		t.Fatal("replaced a busy host")
	}
	if err = os.WriteFile(filepath.Join(dir, "release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	after := await("fresh instance", func(info wire.HostInfo) bool { return info.InstanceID != first.InstanceID })
	if after.UpdatePending || after.Workspace != first.Workspace || after.PID != first.PID {
		t.Fatalf("unexpected replacement: %+v", after)
	}
	output, err := c.JobOutput(t.Context(), job.Job.ID, 0)
	if err != nil || string(output.Data) != "completed\n" {
		t.Fatalf("job did not finish normally: %q, %v", output.Data, err)
	}
}

func TestRuntimeRejectsInvalidReplacement(t *testing.T) {
	image := runningImage()
	if image == nil || image.replaced() {
		t.Fatal("original executable looks outdated")
	}
	image.path = filepath.Join(t.TempDir(), "callosum")
	if image.replaced() {
		t.Fatal("missing binary triggered restart")
	}
	if err := os.Symlink(sessionBinary(t), image.path); err != nil {
		t.Fatal(err)
	}
	if image.replaced() {
		t.Fatal("followed a replacement symlink")
	}
	if err := os.Remove(image.path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(image.path, []byte("incomplete install"), 0700); err != nil { //nolint:gosec // G306: malformed executable in the test directory.
		t.Fatal(err)
	}
	if image.replaced() {
		t.Fatal("incomplete installation triggered restart")
	}
}
