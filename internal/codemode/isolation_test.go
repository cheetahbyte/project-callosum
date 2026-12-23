//go:build unix

package codemode

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"testing"
	"time"
)

const testMemory = 96 << 20

func noCall(context.Context, string, json.RawMessage) (string, bool, error) {
	return "", false, errors.New("no call expected")
}

// peakOf runs script under a memory limit and returns its error and the
// peak resident memory of the worker that evaluated it, in bytes.
func peakOf(t *testing.T, script string, limits Limits) (int64, error) {
	t.Helper()
	var peak int64
	reaped = func(st *os.ProcessState) {
		t.Logf("worker status: %s", st)
		if ru, ok := st.SysUsage().(*syscall.Rusage); ok {
			peak = ru.Maxrss
			if runtime.GOOS != "darwin" {
				peak *= 1024 // kilobytes everywhere but on darwin
			}
		}
	}
	t.Cleanup(func() { reaped = nil })
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	_, err := Run(ctx, script, nil, noCall, limits)
	return peak, err
}

// Each script would need gigabytes if it ran to its end, in a loop, in one
// built-in operation or in one huge reservation. The worker must end at its
// limit with only a small overshoot, and the host must not grow with it.
func TestMemoryHeavyScriptEndsAtItsLimitWithoutExhaustingTheHost(t *testing.T) {
	limits := Limits{Steps: 1 << 40, OutputBytes: 1024, MemoryBytes: testMemory, Compute: time.Minute}
	for name, script := range map[string]string{
		"doubling list":        "x = [0] * 1024\nwhile True:\n    x = x + x",
		"growing strings":      "xs = []\nwhile True:\n    xs.append(\"x\" * (1 << 20) + str(len(xs)))",
		"one huge reservation": "x = [0] * ((1 << 30) - 1)\nprint(len(x))",
		"one huge string":      "x = \"abcdefgh\" * (1 << 26)\ny = x + x\nz = y + y\nprint(len(z))",
	} {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			peak, err := peakOf(t, script, limits)
			runtime.ReadMemStats(&after)
			if !errors.Is(err, ErrMemory) {
				t.Fatalf("err = %v, want ErrMemory (peak %d MiB)", err, peak>>20)
			}
			// The overshoot is what a script fills in one watch interval.
			if peak == 0 || peak > 4*testMemory {
				t.Errorf("worker peak = %d MiB, limit %d MiB", peak>>20, testMemory>>20)
			}
			if grown := int64(after.Sys) - int64(before.Sys); grown > 32<<20 { //nolint:gosec // process sizes fit int64
				t.Errorf("the host grew by %d MiB while the script ran", grown>>20)
			}
		})
	}
}

func TestModestScriptRunsWithinTheMemoryLimit(t *testing.T) {
	limits := Limits{Steps: 1 << 30, OutputBytes: 1024, MemoryBytes: testMemory, Compute: time.Minute}
	// Much garbage, little held: the limit bounds what is held.
	_, err := peakOf(t, "n = 0\nfor i in range(200000):\n    s = \"x\" * 4096 + str(i)\n    n += len(s)\nprint(n)", limits)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
}

func TestComputeLimitStopsAScriptThatStepsDoNot(t *testing.T) {
	limits := Limits{Steps: 1 << 60, OutputBytes: 1024, MemoryBytes: testMemory, Compute: 300 * time.Millisecond}
	begin := time.Now()
	_, err := peakOf(t, "while True:\n    pass", limits)
	if !errors.Is(err, ErrTime) {
		t.Fatalf("err = %v, want ErrTime", err)
	}
	if took := time.Since(begin); took > 20*time.Second {
		t.Errorf("stopped after %s", took)
	}
}

// Waiting for the host is not computing: a slow call does not spend the
// compute limit.
func TestTimeInACallIsNotComputeTime(t *testing.T) {
	limits := Limits{Steps: 1 << 20, OutputBytes: 1024, MemoryBytes: testMemory, Compute: 400 * time.Millisecond}
	slow := func(context.Context, string, json.RawMessage) (string, bool, error) {
		time.Sleep(1200 * time.Millisecond)
		return `{"ok":true}`, false, nil
	}
	res, err := Run(t.Context(), `print(tools.read("a")["ok"])`, []Tool{{Name: "read", Params: []string{"path"}}}, slow, limits)
	if err != nil || res.Output != "True\n" {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
}

// A worker whose host went away ends by itself instead of lingering.
func TestWorkerEndsWhenItsHostIsGone(t *testing.T) {
	w, err := startWorker(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	limits := Limits{Steps: 1 << 20, OutputBytes: 1024, MemoryBytes: testMemory, Compute: time.Minute}
	if err := writeFrame(w.in, frame{Type: frameRun, Script: `tools.read("a")`, Tools: []Tool{{Name: "read", Params: []string{"path"}}}, Limits: &limits}); err != nil {
		t.Fatal(err)
	}
	if f, err := readFrame(w.out); err != nil || f.Type != frameCall {
		t.Fatalf("frame = %+v, err = %v", f, err)
	}
	_, _ = w.in.Close(), w.out.Close() // the host dies while the call is held
	done := make(chan error, 1)
	go func() { done <- w.cmd.Wait() }()
	select {
	case err := <-done:
		if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() != exitProtocol {
			t.Errorf("worker ended with %v", err)
		}
	case <-time.After(20 * time.Second):
		_ = w.cmd.Process.Kill()
		t.Fatal("the worker outlived its host")
	}
}

func TestWorkerRefusesARequestWithoutLimits(t *testing.T) {
	w, err := startWorker(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer w.stop()
	if err := writeFrame(w.in, frame{Type: frameRun, Script: "print(1)", Limits: &Limits{Steps: 10, OutputBytes: 10}}); err != nil {
		t.Fatal(err)
	}
	if f, err := readFrame(w.out); err == nil {
		t.Fatalf("an unbounded script ran: %+v", f)
	}
}
