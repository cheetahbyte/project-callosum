package rpc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

type testTransportWriter struct {
	io.WriteCloser
	write func([]byte) (int, error)
}

func (w testTransportWriter) SetWriteDeadline(time.Time) error { return nil }
func (w testTransportWriter) Write(p []byte) (int, error)      { return w.write(p) }

func awaitTransport[T interface{}](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("transport did not unblock")
		var zero T
		return zero
	}
}

func TestTransportDrainsAfterFatalFrame(t *testing.T) {
	input := io.NopCloser(strings.NewReader("{\"id\":1,\"method\":\"hello\",\"params\":{\"version\":1}}\n\n"))
	var output bytes.Buffer
	out := testTransportWriter{WriteCloser: discardTransportOutput{}, write: output.Write}
	fatal := errors.New("fatal input")
	err := serveTransport(context.Background(), input, out, func(_ context.Context, in <-chan inputFrame, send func(interface{}) bool) error {
		first, second := awaitTransport(t, in), awaitTransport(t, in)
		if first.request.ID != 1 || first.problem != nil || first.err != nil || second.problem == nil || !second.problem.Fatal {
			t.Errorf("unexpected frames: %#v %#v", first, second)
			return fatal
		}
		if !send(map[string]int{"id": 1}) || !send(map[string]string{"error": second.problem.Code}) {
			t.Error("failed to enqueue drainable output")
		}
		return fatal
	})
	if !errors.Is(err, fatal) || output.String() != "{\"id\":1}\n{\"error\":\"invalid_frame\"}\n" {
		t.Fatalf("err = %v, output = %q", err, output.String())
	}
}

type discardTransportOutput struct{}

func (discardTransportOutput) Close() error                { return nil }
func (discardTransportOutput) Write(p []byte) (int, error) { return len(p), nil }

func TestTransportOverflowCountsInFlightAndStopsWriting(t *testing.T) {
	input, unused := io.Pipe()
	t.Cleanup(func() { _ = unused.Close() })
	reader, writer := io.Pipe()
	t.Cleanup(func() { _ = reader.Close() })
	started := make(chan string, maxOutputFrames)
	out := testTransportWriter{WriteCloser: writer, write: func(p []byte) (int, error) {
		started <- string(p)
		return writer.Write(p)
	}}
	err := serveTransport(context.Background(), input, out, func(ctx context.Context, _ <-chan inputFrame, send func(interface{}) bool) error {
		if !send(0) || awaitTransport(t, started) != "0\n" {
			return errors.New("first frame not written in order")
		}
		for i := 1; i < maxOutputFrames; i++ {
			if !send(i) {
				return fmt.Errorf("frame %d rejected early", i)
			}
		}
		if send(maxOutputFrames) || send(-1) {
			return errors.New("overflow accepted")
		}
		awaitTransport(t, ctx.Done())
		return ctx.Err()
	})
	if err == nil || !strings.Contains(err.Error(), "exceeded 256 frames") {
		t.Fatalf("expected queue overflow, got %v", err)
	}
	if len(started) != 0 {
		t.Fatal("writer started another frame after transport overflow")
	}
}

func TestTransportWriteFailureCancelsWork(t *testing.T) {
	input, unused := io.Pipe()
	t.Cleanup(func() { _ = unused.Close() })
	var writes []string
	broken := errors.New("broken output")
	out := testTransportWriter{WriteCloser: discardTransportOutput{}, write: func(p []byte) (int, error) {
		writes = append(writes, string(p))
		if len(writes) == 2 {
			return 0, broken
		}
		return len(p), nil
	}}
	err := serveTransport(context.Background(), input, out, func(ctx context.Context, _ <-chan inputFrame, send func(interface{}) bool) error {
		for _, n := range [3]int{1, 2, 3} {
			send(n)
		}
		awaitTransport(t, ctx.Done())
		return ctx.Err()
	})
	if !errors.Is(err, broken) || len(writes) != 2 || writes[0] != "1\n" || writes[1] != "2\n" {
		t.Fatalf("err = %v, attempted writes = %q", err, writes)
	}
}

func TestTransportPartialWrites(t *testing.T) {
	var output bytes.Buffer
	var writes int
	out := testTransportWriter{WriteCloser: discardTransportOutput{}, write: func(p []byte) (int, error) {
		writes++
		switch writes {
		case 1:
			n, _ := output.Write(p[:1])
			return n, io.ErrShortWrite
		case 2:
			return output.Write(p[:1])
		default:
			return output.Write(p)
		}
	}}
	err := writeFrame(t.Context(), out, []byte("123\n"), writeTimeout)
	if err != nil || output.String() != "123\n" || writes != 3 {
		t.Fatalf("partial write lost progress: writes = %d, output = %q, err = %v", writes, output.String(), err)
	}
}

type observedPipeWriter struct {
	*os.File
	started chan struct{}
}

func (w observedPipeWriter) Write(p []byte) (int, error) {
	close(w.started)
	return w.File.Write(p)
}

func TestTransportCancellationInterruptsPipes(t *testing.T) {
	in, stdin, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close() }()
	stdout, out, err := os.Pipe()
	if err != nil {
		_ = in.Close()
		t.Fatal(err)
	}
	defer func() { _ = stdout.Close() }()
	started := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- serveTransport(ctx, in, observedPipeWriter{out, started}, func(ctx context.Context, _ <-chan inputFrame, send func(interface{}) bool) error {
			send(strings.Repeat("x", 4<<20))
			<-ctx.Done()
			return ctx.Err()
		})
	}()
	awaitTransport(t, started)
	cancel()
	if err := awaitTransport(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestTransportEOFDeliveredWhileWaiting(t *testing.T) {
	input, stdin := io.Pipe()
	defer func() { _ = stdin.Close() }()
	out := testTransportWriter{WriteCloser: discardTransportOutput{}, write: func(p []byte) (int, error) { return len(p), nil }}
	waiting := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- serveTransport(context.Background(), input, out, func(_ context.Context, in <-chan inputFrame, _ func(interface{}) bool) error {
			close(waiting)
			frame := <-in
			if !errors.Is(frame.err, io.EOF) {
				return fmt.Errorf("expected EOF frame, got %#v", frame)
			}
			return nil
		})
	}()
	awaitTransport(t, waiting)
	_ = stdin.Close()
	if err := awaitTransport(t, done); err != nil {
		t.Fatal(err)
	}
}
