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

var (
	ErrSteps  = errors.New("the script was stopped: it ran more steps than allowed")
	ErrMemory = errors.New("the script was stopped: it used more memory than allowed")
	ErrTime   = errors.New("the script was stopped: it computed for longer than allowed")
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

type Call func(ctx context.Context, name string, args json.RawMessage) (result string, failed bool, err error)

// Limits bounds one script. Every field must be positive.
type Limits struct {
	Steps       uint64
	OutputBytes int
	// MemoryBytes bounds the memory of the interpreter process, its own
	// baseline of a few megabytes included.
	MemoryBytes int64
	Compute     time.Duration
}

type Result struct {
	// Output is the printed text, one line per print, cut at
	// Limits.OutputBytes on a rune boundary.
	Output    string
	Truncated bool
}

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

type worker struct {
	stderr fatalPrefix
	cmd    *exec.Cmd
	in     *os.File
	out    *os.File
}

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
	_, _ = inR.Close(), outW.Close()
	if err != nil {
		_, _ = inW.Close(), outR.Close()
		return nil, err
	}
	return w, nil
}

var reaped func(*os.ProcessState)

func (w *worker) stop() {
	_ = w.cmd.Process.Kill()
	_ = w.cmd.Wait()
	if reaped != nil {
		reaped(w.cmd.ProcessState)
	}
	_, _ = w.in.Close(), w.out.Close()
}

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
