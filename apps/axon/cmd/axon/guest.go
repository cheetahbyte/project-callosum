package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/cheetahbyte/axon/internal/guest"
)

func init() { commands["guest"] = runGuest }

// runGuest serves the guest protocol on stdin and stdout in the working
// directory. It reads no configuration, credentials, or session.
func runGuest(args []string) int {
	if len(args) != 0 {
		fmt.Fprintln(os.Stderr, "usage: axon guest")
		return 2
	}
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "axon:", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	// Pollable copies, so that Serve's closing them ends a read or write
	// that waits on a peer, and a closed output is an error, not SIGPIPE.
	in, restoreIn, err := openRPCStream(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "axon: guest stdin:", err)
		return 1
	}
	defer restoreIn()
	out, restoreOut, err := openRPCStream(os.Stdout)
	if err != nil {
		_ = in.Close()
		fmt.Fprintln(os.Stderr, "axon: guest stdout:", err)
		return 1
	}
	defer restoreOut()
	if err := guest.Serve(ctx, in, out, cwd); err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "axon:", err)
		return 1
	}
	return 0
}
