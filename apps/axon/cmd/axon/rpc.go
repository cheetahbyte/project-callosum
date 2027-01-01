package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/rpc"
	"golang.org/x/sys/unix"
)

func init() {
	commands["rpc"] = runRPC
	usageArgs["rpc"] = "[stdio]"
}

func runRPC(args []string) int {
	options, err := parseRPC(args, os.Stderr)
	if err != nil {
		return 2
	}
	options.Cwd, err = os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "axon:", err)
		return 1
	}
	return rpcStdio(options)
}

func parseRPC(args []string, output io.Writer) (app.Options, error) {
	if len(args) > 0 && args[0] == "stdio" {
		args = args[1:]
	}
	fs := flag.NewFlagSet("rpc", flag.ContinueOnError)
	fs.SetOutput(output)
	resume := fs.String("resume", "", "continue a saved session: an id, a path, or last")
	model := fs.String("model", "", "model as provider/model")
	effort := fs.String("effort", "", "thinking level: off, minimal, low, medium, high, xhigh")
	readOnly := fs.Bool("ro", false, "read-only mode: refuse edit and write; --ro=false turns it off for a resumed session")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(output, "usage: axon rpc [stdio] [--ro] [--resume <id|path|last>] [--model <provider/model>] [--effort <level>]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return app.Options{}, err
	}
	if fs.NArg() != 0 {
		err := errors.New("rpc expects [stdio] followed by flags, not a positional prompt")
		_, _ = fmt.Fprintln(output, "axon:", err)
		return app.Options{}, err
	}
	var mode *bool
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "ro" {
			mode = readOnly
		}
	})
	if *effort != "" && !slices.Contains(config.ThinkingLevels, *effort) {
		err := fmt.Errorf("unknown thinking level %q: use one of %s", *effort, strings.Join(config.ThinkingLevels, ", "))
		_, _ = fmt.Fprintln(output, "axon:", err)
		return app.Options{}, err
	}
	return app.Options{Model: *model, Thinking: *effort, Resume: *resume, ReadOnly: mode}, nil
}

func rpcStdio(options app.Options) int {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGHUP, syscall.SIGTERM)
	defer signal.Stop(signals)
	brokenPipe := make(chan os.Signal, 1)
	signal.Notify(brokenPipe, syscall.SIGPIPE)
	defer signal.Stop(brokenPipe)

	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan int, 1)
	go func() {
		select {
		case sig := <-signals:
			cancel()
			stopped <- 128 + int(sig.(syscall.Signal))
		case <-ctx.Done():
			stopped <- 0
		}
	}()
	defer cancel()

	err := withRPCStreams(ctx, options)
	cancel()
	if code := <-stopped; code != 0 {
		return code
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "axon:", err)
		return 1
	}
	return 0
}

func withRPCStreams(ctx context.Context, options app.Options) error {
	in, restoreIn, err := openRPCStream(os.Stdin)
	if err != nil {
		return fmt.Errorf("RPC stdin: %w", err)
	}
	defer restoreIn()
	out, restoreOut, err := openRPCStream(os.Stdout)
	if err != nil {
		_ = in.Close()
		return fmt.Errorf("RPC stdout: %w", err)
	}
	defer restoreOut()
	return rpc.Serve(ctx, in, out, options)
}

type rpcStream struct {
	*os.File
	raw syscall.RawConn
}

func (s rpcStream) SetWriteDeadline(t time.Time) error {
	if s.raw == nil {
		return nil
	}
	return s.File.SetWriteDeadline(t)
}

func (s rpcStream) Write(p []byte) (int, error) {
	if s.raw == nil {
		return s.File.Write(p)
	}
	// Report each successful OS write so the next progress window starts
	// immediately, rather than when os.File's whole-buffer write returns.
	var n int
	var writeErr error
	if err := s.raw.Write(func(fd uintptr) bool {
		for {
			n, writeErr = unix.Write(int(fd), p)
			if !errors.Is(writeErr, unix.EINTR) {
				return !errors.Is(writeErr, unix.EAGAIN)
			}
		}
	}); err != nil {
		return 0, err
	}
	if writeErr != nil {
		return 0, writeErr
	}
	if n != len(p) {
		return n, io.ErrShortWrite
	}
	return n, nil
}

func openRPCStream(file *os.File) (rpcStream, func(), error) {
	info, err := file.Stat()
	if err != nil {
		return rpcStream{}, nil, err
	}
	regular := info.Mode().IsRegular()
	if !regular && info.Mode()&os.ModeDevice != 0 {
		if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(info, null) {
			regular = true
		}
	}
	fd := file.Fd()
	dup, err := unix.FcntlInt(fd, unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		return rpcStream{}, nil, err
	}
	restore := func() {}
	if !regular {
		flags, err := unix.FcntlInt(uintptr(dup), unix.F_GETFL, 0)
		if err != nil {
			_ = unix.Close(dup)
			return rpcStream{}, nil, err
		}
		// Inherited descriptors are blocking by default. NewFile only attaches
		// them to the runtime poller if they are already nonblocking.
		if flags&unix.O_NONBLOCK == 0 {
			if err := unix.SetNonblock(dup, true); err != nil {
				_ = unix.Close(dup)
				return rpcStream{}, nil, err
			}
			restore = func() {
				_, _ = unix.FcntlInt(fd, unix.F_SETFL, flags)
			}
		}
	}
	stream := rpcStream{File: os.NewFile(uintptr(dup), file.Name())}
	if !regular {
		err := stream.SetDeadline(time.Time{})
		if err == nil {
			stream.raw, err = stream.SyscallConn()
		}
		if err != nil {
			_ = stream.Close()
			restore()
			return rpcStream{}, nil, err
		}
	}
	return stream, restore, nil
}
