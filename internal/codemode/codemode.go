// Package codemode evaluates one Starlark script whose only way to reach
// anything outside itself is a fixed set of host tools:
//
//	res, err := codemode.Run(ctx, script, tools, call, limits)
//
// The script sees Starlark's own built-ins, json, print and a tools module
// with one function per offered Tool. It has no load, filesystem, network,
// environment, clock or process access: every such effect is a tools call,
// which the host performs and accounts for. Direct calls run one at a time;
// parallel hands a batch to the host and preserves the order of its outcomes.
//
// The interpreter runs in a worker process of its own, never in the
// caller's: a copy of the running executable, started without inheriting
// the caller’s environment and talking only over its standard input and output. The
// worker ends itself when its memory or computing time passes Limits, and
// the host kills it when ctx ends, so a script cannot exhaust or stall the
// process that owns the run, even inside a single built-in operation. Any
// executable that links this package serves as that worker: its init takes
// over the process when the worker variable is set, before main runs.
//
// The worker is a resource boundary, not an OS sandbox: it holds no
// capability to drop, because the interpreter gives a script none.
package codemode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"time"
)

// Reasons a script was stopped at one of its Limits.
var (
	// ErrSteps reports a script stopped at Limits.Steps.
	ErrSteps = errors.New("the script was stopped: it ran more steps than allowed")
	// ErrMemory reports a script stopped at Limits.MemoryBytes.
	ErrMemory = errors.New("the script was stopped: it used more memory than allowed")
	// ErrTime reports a script stopped at Limits.Compute.
	ErrTime = errors.New("the script was stopped: it computed for longer than allowed")
	// ErrWorker reports an interpreter that could not be started or ended
	// without a result. The script may have made some of its calls.
	ErrWorker = errors.New("the script interpreter is unavailable or stopped unexpectedly")
)

// Tool is one host tool offered to the script as tools.Name. Params names
// its arguments in positional order; any argument may also be passed by
// keyword.
type Tool struct {
	Description string          `json:"description,omitempty"`
	Schema      json.RawMessage `json:"schema,omitempty"`
	Name        string          `json:"name"`
	Params      []string        `json:"params"`
}

// Call performs one nested tool call with args, a JSON object of the
// arguments the script passed: strings, integers and booleans, in Params
// order then keyword order, omitting None. It returns the tool's result,
// which the script receives decoded when it is JSON and as a string
// otherwise. failed reports a call that did not succeed: the script then
// receives {"error": result} and continues. A non-nil error ends the script
// with that error.
type Call func(ctx context.Context, name string, args json.RawMessage) (result string, failed bool, err error)

// Limits bounds one script. Every field must be positive.
type Limits struct {
	Steps       uint64 // Starlark computation steps
	OutputBytes int    // bytes of printed output kept
	// MemoryBytes bounds the memory of the interpreter process, its own
	// baseline of a few megabytes included.
	MemoryBytes int64
	// Compute bounds the time the script spends computing; time spent
	// waiting for a Call is not counted, and is bounded by ctx.
	Compute time.Duration
}

// Result is what a script printed.
type Result struct {
	// Output is the printed text, one line per print, cut at
	// Limits.OutputBytes on a rune boundary.
	Output string
	// Truncated reports that the script printed more than Output holds.
	Truncated bool
}

// maxArgsBytes bounds the encoded arguments of one nested call.
const maxArgsBytes = 64 << 10

// Run evaluates script until it ends, fails, exceeds limits or ctx ends.
// The script is parsed and its names resolved first: a script that is not
// valid, or names something it was not given, makes no call. Result holds
// what was printed until then, whatever the error: a host error from call
// as returned, ctx's error after cancellation, ErrSteps, ErrMemory,
// ErrTime, ErrWorker, or the script's own failure with its position.
func Run(ctx context.Context, script string, tools []Tool, call Call, limits Limits) (Result, error) {
	return RunWithBatch(ctx, script, tools, call, nil, limits)
}

// RunWithBatch delegates parallel calls to batch, or invokes call serially if batch is nil.
func RunWithBatch(ctx context.Context, script string, tools []Tool, call Call, batch Batch, limits Limits) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	w, err := startWorker(ctx)
	if err != nil {
		return Result{}, ErrWorker
	}
	defer w.stop()
	var res Result
	if err := writeFrame(w.in, frame{Type: frameRun, Script: script, Tools: tools, Limits: &limits}); err != nil {
		return res, w.ended(ctx)
	}
	for {
		f, err := readFrame(w.out)
		if err != nil {
			return res, w.ended(ctx)
		}
		switch f.Type {
		case framePrint:
			res.Output += f.Text
			res.Truncated = res.Truncated || f.Truncated
			if len(res.Output) > limits.OutputBytes {
				return res, ErrWorker // the worker caps its output; more is a broken worker
			}
		case frameCall:
			if err := w.replyCall(ctx, f, call); err != nil {
				return res, err
			}
		case frameBatch:
			answer, err := answerBatch(ctx, f.Calls, call, batch)
			if err != nil {
				return res, err
			}
			if err := writeFrame(w.in, answer); err != nil {
				return res, w.ended(ctx)
			}
		case frameDone:
			switch {
			case f.Steps:
				return res, ErrSteps
			case f.Text != "":
				return res, errors.New(f.Text)
			}
			return res, nil
		default:
			return res, ErrWorker
		}
	}
}

func (w *worker) replyCall(ctx context.Context, req frame, call Call) error {
	text, failed, err := call(ctx, req.Name, req.Args)
	if err != nil {
		return err
	}
	if len(text) > maxFrameBytes/2 {
		text, failed = "the result is too large for a script", true
	}
	if err := writeFrame(w.in, frame{Type: frameResult, Text: text, Failed: failed}); err != nil {
		return w.ended(ctx)
	}
	return nil
}

// worker is the interpreter process of one Run.
type worker struct {
	stderr fatalPrefix
	cmd    *exec.Cmd
	in     *os.File // the worker's standard input
	out    *os.File // the worker's standard output
}

// startWorker starts this executable as an interpreter that ctx kills.
func startWorker(ctx context.Context) (*worker, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		_, _ = inR.Close(), inW.Close()
		return nil, err
	}
	cmd := exec.CommandContext(ctx, exe) //nolint:gosec // the running executable itself, with no arguments
	cmd.Args = []string{workerName}
	// The script interpreter is serial. Scaling GC threads with the host
	// CPU count can exhaust the worker's address space on thread stacks.
	cmd.Env = []string{workerEnv + "=" + workerToken}
	if runtime.GOOS == "linux" {
		cmd.Env = append(cmd.Env, "GOMAXPROCS=1")
	}
	w := &worker{cmd: cmd, in: inW, out: outR}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inR, outW, &w.stderr
	err = cmd.Start()
	_, _ = inR.Close(), outW.Close() // the worker holds its own copies
	if err != nil {
		_, _ = inW.Close(), outR.Close()
		return nil, err
	}
	return w, nil
}

// reaped, when set by a test, sees every worker after it ended.
var reaped func(*os.ProcessState)

// stop kills the worker, if it still runs, and reaps it.
func (w *worker) stop() {
	_ = w.cmd.Process.Kill()
	_ = w.cmd.Wait()
	if reaped != nil {
		reaped(w.cmd.ProcessState)
	}
	_, _ = w.in.Close(), w.out.Close()
}

// ended explains why the worker went away without a result: ctx ended, it
// stopped itself at a limit, or it broke.
func (w *worker) ended(ctx context.Context) error {
	err := w.cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		// A kernel allocation refusal can stop the runtime before it
		// finishes writing its fatal report or sets a normal exit code.
		if w.stderr.allocationFailed() {
			return ErrMemory
		}
		switch exit.ExitCode() {
		case exitMemory:
			return ErrMemory
		case exitTime:
			return ErrTime
		}
	}
	return ErrWorker
}

// Only the runtime can write worker stderr. Keep a bounded prefix for
// classification; never return a runtime dump to the caller.
type fatalPrefix []byte

func (p *fatalPrefix) Write(b []byte) (int, error) {
	*p = append(*p, b[:min(len(b), 1024-len(*p))]...)
	return len(b), nil
}

func (p fatalPrefix) allocationFailed() bool {
	// Race instrumentation and translated processes can exhaust the mapping
	// allowance before the Go allocator does. Other failures remain ErrWorker.
	for _, msg := range []string{
		"runtime: out of memory",
		"runtime: cannot allocate memory",
		// In race builds Go cannot fall back to another heap region when
		// the kernel rejects all reservation hints (runtime/malloc.go).
		"fatal error: too many address space collisions for -race mode",
		"ThreadSanitizer failed to allocate ",
		"rosetta error: mmap_anonymous_rw mmap failed",
	} {
		if bytes.Contains(p, []byte(msg)) {
			return true
		}
	}
	return false
}
