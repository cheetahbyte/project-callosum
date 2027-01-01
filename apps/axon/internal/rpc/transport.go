package rpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
)

const (
	maxOutputFrames = 256
	maxOutputBytes  = 64 << 20
	writeTimeout    = 30 * time.Second
)

type inputFrame struct {
	request request
	problem *protocolError
	err     error
}

type deadlineWriter interface {
	io.WriteCloser
	SetWriteDeadline(time.Time) error
}

// Serve takes ownership of input and output. Closing either stream must release
// any blocked I/O on that stream. Output must also support write deadlines.
func Serve(ctx context.Context, input io.ReadCloser, output deadlineWriter, options app.Options) error {
	return serveTransport(ctx, input, output, func(ctx context.Context, in <-chan inputFrame, send func(interface{}) bool) error {
		return drive(ctx, in, send, options)
	})
}

func serveTransport(ctx context.Context, input io.ReadCloser, output deadlineWriter, run func(context.Context, <-chan inputFrame, func(interface{}) bool) error) error {
	work, stopWork := context.WithCancel(ctx)
	defer stopWork()
	writes, stopWrites := context.WithCancel(ctx)
	defer stopWrites()

	out := &outputQueue{ctx: writes, frames: make(chan []byte, maxOutputFrames), abort: func() {
		stopWork()
		stopWrites()
	}}
	closed := make(chan struct{})
	stopClose := context.AfterFunc(writes, func() {
		_ = output.Close()
		close(closed)
	})
	defer func() {
		if stopClose() {
			_ = output.Close()
		} else {
			<-closed
		}
	}()

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		out.write(output, writeTimeout)
	}()
	in := make(chan inputFrame, 1)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		defer close(in)
		readFrames(work, input, in, out.fail)
	}()

	err := run(work, in, out.send)
	stopWork()
	_ = input.Close()
	<-readerDone
	out.seal()
	<-writerDone
	if out.err != nil {
		return out.err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func readFrames(ctx context.Context, input io.Reader, in chan<- inputFrame, fail func(error)) {
	reader := bufio.NewReader(input)
	var lastID int64
	for ctx.Err() == nil {
		req, problem, err := readRequest(reader, lastID)
		if err != nil && !errors.Is(err, io.EOF) {
			if ctx.Err() == nil {
				fail(fmt.Errorf("RPC read: %w", err))
			}
			return
		}
		if req.ID != 0 {
			lastID = req.ID
		}
		select {
		case in <- inputFrame{request: req, problem: problem, err: err}:
		case <-ctx.Done():
			return
		}
		// Don't read past an explicit shutdown; a following read error must
		// not invalidate the reply. Invalid parameters don't shut down.
		if err != nil || (problem != nil && problem.Fatal) ||
			(problem == nil && req.Method == "shutdown" && params(req.Params, &struct{}{}) == nil) {
			return
		}
	}
}

type outputQueue struct {
	ctx    context.Context
	frames chan []byte
	abort  func()

	mu     sync.Mutex
	count  int
	bytes  int
	sealed bool
	err    error
}

func (q *outputQueue) send(value interface{}) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.sealed || q.ctx.Err() != nil || q.err != nil {
		return false
	}
	if q.count == maxOutputFrames {
		q.failLocked(errors.New("RPC output queue exceeded 256 frames"))
		return false
	}
	frame, err := json.Marshal(value)
	if err != nil {
		q.failLocked(fmt.Errorf("RPC encode: %w", err))
		return false
	}
	if len(frame)+1 > maxOutputBytes-q.bytes {
		q.failLocked(errors.New("RPC output queue exceeded 64 MiB"))
		return false
	}
	frame = append(frame, '\n')
	q.count++
	q.bytes += len(frame)
	q.frames <- frame
	return true
}

func (q *outputQueue) fail(err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.failLocked(err)
}

func (q *outputQueue) failLocked(err error) {
	if q.err == nil && q.ctx.Err() == nil {
		q.err = err
		q.abort()
	}
}

func (q *outputQueue) seal() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.sealed {
		return
	}
	q.sealed = true
	close(q.frames)
}

func (q *outputQueue) write(output deadlineWriter, timeout time.Duration) {
	for {
		select {
		case <-q.ctx.Done():
			return
		case frame, ok := <-q.frames:
			if !ok || q.ctx.Err() != nil {
				return
			}
			err := writeFrame(q.ctx, output, frame, timeout)
			if err != nil {
				q.fail(fmt.Errorf("RPC write: %w", err))
				return
			}
			q.mu.Lock()
			q.bytes -= len(frame)
			q.count--
			q.mu.Unlock()
		}
	}
}

func writeFrame(ctx context.Context, output deadlineWriter, frame []byte, timeout time.Duration) error {
	for len(frame) != 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := output.SetWriteDeadline(time.Now().Add(timeout)); err != nil {
			return err
		}
		n, err := output.Write(frame)
		frame = frame[n:]
		if err != nil {
			// A short or timed-out write can still move the stream forward.
			if n == 0 || (!errors.Is(err, io.ErrShortWrite) && !errors.Is(err, os.ErrDeadlineExceeded)) {
				return err
			}
		} else if n == 0 {
			return io.ErrNoProgress
		}
	}
	return output.SetWriteDeadline(time.Time{})
}
