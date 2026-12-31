package codemode

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"runtime/metrics"
	"sync"
	"time"
)

// A process is an interpreter worker when workerEnv holds workerToken.
// Only startWorker sets it, alongside the worker scheduler setting.
const (
	workerName  = "callosum-code-worker"
	workerEnv   = "CALLOSUM_CODE_WORKER"
	workerToken = "starlark-v1"
)

// Exit statuses of a worker that stopped itself.
const (
	exitMemory   = 3
	exitTime     = 4
	exitProtocol = 5
)

// watchInterval is how often a worker checks its memory and computing time.
const watchInterval = time.Millisecond

// Frame types. The host sends run, then one result per call; the worker
// sends print and call frames and ends with done.
const (
	frameRun         = "run"
	frameCall        = "call"
	frameBatch       = "batch"
	frameBatchResult = "batch_result"
	frameResult      = "result"
	framePrint       = "print"
	frameDone        = "done"
)

// maxFrameBytes bounds one message between host and worker.
const maxFrameBytes = 1 << 20

// frame is one message between host and worker.
type frame struct {
	Type string `json:"type"`
	// run
	Script string  `json:"script,omitempty"`
	Tools  []Tool  `json:"tools,omitempty"`
	Limits *Limits `json:"limits,omitempty"`
	// call
	Name    string          `json:"name,omitempty"`
	Args    json.RawMessage `json:"args,omitempty"`
	Calls   []Invocation    `json:"calls,omitempty"`
	Results []Outcome       `json:"results,omitempty"`
	// Text is printed output (print), a call's result (result) or the
	// script's failure (done; empty when it ended normally).
	Text      string `json:"text,omitempty"`
	Truncated bool   `json:"truncated,omitempty"` // print: output was cut here
	Failed    bool   `json:"failed,omitempty"`    // result: the call did not succeed
	Steps     bool   `json:"steps,omitempty"`     // done: stopped at the step limit
}

func writeFrame(w io.Writer, f frame) error {
	body, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if len(body) > maxFrameBytes {
		return errors.New("codemode: frame too large")
	}
	// One write, so a frame is never interleaved or half sent by a reader's view.
	_, err = w.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(body))), body...)) //nolint:gosec // bounded by maxFrameBytes above
	return err
}

func readFrame(r io.Reader) (frame, error) {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return frame{}, err
	}
	n := binary.BigEndian.Uint32(head[:])
	if n > maxFrameBytes {
		return frame{}, errors.New("codemode: frame too large")
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return frame{}, err
	}
	var f frame
	err := json.Unmarshal(body, &f)
	return f, err
}

// init turns the process into an interpreter worker when it was started as
// one, before main or any other package of the executable does anything.
// An init is the only place that works for every executable that links the
// runtime, test binaries included, without each main having to cooperate.
func init() {
	if os.Getenv(workerEnv) == workerToken {
		os.Exit(serve(os.Stdin, os.Stdout))
	}
}

// serve runs the one script the host sends and returns the exit status.
func serve(in io.Reader, out io.Writer) int {
	req, err := readFrame(in)
	if err != nil || req.Type != frameRun || req.Limits == nil {
		return exitProtocol
	}
	limits := *req.Limits
	if limits.MemoryBytes <= 0 || limits.Compute <= 0 || limits.OutputBytes <= 0 || limits.Steps == 0 {
		return exitProtocol
	}
	if err := boundAllocation(limits.MemoryBytes); err != nil {
		return exitProtocol
	}
	// No Go runtime memory limit is set: a collection it forces can pause the
	// watch below while a script fills a large value. The default pacing
	// keeps garbage within about twice what the script holds.
	clock := &computeClock{start: time.Now()}
	go watch(limits, clock)

	broken := false

	exchange := func(request frame, responseType string) (frame, error) {
		clock.wait(true)
		defer clock.wait(false)
		if writeFrame(out, request) == nil {
			res, err := readFrame(in)
			if err == nil && res.Type == responseType {
				return res, nil
			}
		}
		broken = true
		return frame{}, errors.New("the host is gone")
	}
	call := func(name string, args json.RawMessage) (string, bool, error) {
		res, err := exchange(frame{Type: frameCall, Name: name, Args: args}, frameResult)
		return res.Text, res.Failed, err
	}
	batch := func(calls []Invocation) ([]Outcome, error) {
		res, err := exchange(frame{Type: frameBatch, Calls: calls}, frameBatchResult)
		return res.Results, err
	}
	emit := func(text string, truncated bool) {
		if writeFrame(out, frame{Type: framePrint, Text: text, Truncated: truncated}) != nil {
			broken = true
		}
	}
	steps, scriptErr := evaluate(req.Script, req.Tools, limits, call, batch, emit)
	if broken {
		return exitProtocol
	}
	done := frame{Type: frameDone, Steps: steps}
	if scriptErr != nil && !steps {
		done.Text = scriptErr.Error()
		if len(done.Text) > maxFrameBytes/2 {
			done.Text = done.Text[:maxFrameBytes/2]
		}
		if done.Text == "" {
			done.Text = "the script failed"
		}
	}
	if writeFrame(out, done) != nil {
		return exitProtocol
	}
	return 0
}

// computeClock measures the time a script computes: all the time since
// start that was not spent waiting for the host to answer a call.
type computeClock struct {
	mu      sync.Mutex
	start   time.Time
	waited  time.Duration
	waiting time.Time // when the current wait began; zero while computing
}

func (c *computeClock) wait(begin bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if begin {
		c.waiting = time.Now()
		return
	}
	c.waited += time.Since(c.waiting)
	c.waiting = time.Time{}
}

func (c *computeClock) computed() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	d := now.Sub(c.start) - c.waited
	if !c.waiting.IsZero() {
		d -= now.Sub(c.waiting)
	}
	return d
}

// watch ends the process once it holds more memory or has computed for
// longer than limits allow. It exits rather than asking the interpreter to
// stop, because one built-in operation can allocate or compute without end
// between two steps. A huge allocation is counted when it is reserved,
// before the script can fill it.
func watch(limits Limits, clock *computeClock) {
	samples := []metrics.Sample{
		{Name: "/memory/classes/total:bytes"},
		{Name: "/memory/classes/heap/released:bytes"},
	}
	for range time.Tick(watchInterval) {
		metrics.Read(samples)
		held := samples[0].Value.Uint64() - samples[1].Value.Uint64()
		if limits.MemoryBytes > 0 && held > uint64(limits.MemoryBytes) {
			os.Exit(exitMemory)
		}
		if clock.computed() > limits.Compute {
			os.Exit(exitTime)
		}
	}
}
