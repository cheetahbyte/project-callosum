// Command external-client is a program outside the Callosum module that sends
// one prompt to the running host of a workspace and streams the reply.
//
//	external-client [-workspace DIR] [-socket PATH] [-conversation ID] [-request-id ID] PROMPT
//	external-client [-workspace DIR] [-socket PATH] -list
//
// Ctrl-C detaches; the run continues on the host.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/cheetahbyte/project-callosum/client"
)

const callTimeout = 30 * time.Second

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "external-client:", err)
		os.Exit(1)
	}
}

func run() error {
	workspace := flag.String("workspace", ".", "directory whose host to use")
	socket := flag.String("socket", "", "socket of a host started with --socket")
	conversation := flag.String("conversation", "", "conversation to continue")
	requestID := flag.String("request-id", client.NewRequestID(), "ID that makes a resend safe")
	list := flag.Bool("list", false, "list saved conversations")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	call, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()

	c, err := client.Open(call, client.Options{Workspace: *workspace, Socket: *socket})
	if errors.Is(err, client.ErrUnavailable) {
		return fmt.Errorf("%w; start one with: callosum host serve", err)
	}
	if err != nil {
		return err
	}
	defer c.Close()

	if *list {
		conversations, listErr := c.Conversations(call)
		for _, s := range conversations {
			fmt.Printf("%s\t%s\t%s\n", s.ID, s.State, s.Title)
		}
		return listErr
	}

	started, err := c.Start(call, client.StartRequest{
		RequestID: *requestID, Prompt: flag.Arg(0), ConversationID: *conversation,
	})
	if err != nil {
		var refused *client.Error
		if errors.As(err, &refused) || errors.Is(err, client.ErrUnavailable) {
			return err
		}
		return fmt.Errorf("%w; the run may have started, resend with -request-id %s", err, *requestID)
	}
	fmt.Fprintf(os.Stderr, "conversation=%s run=%s duplicate=%t\n",
		started.Run.ConversationID, started.Run.RunID, started.Duplicate)

	view, err := c.Follow(ctx, started.Run.RunID, client.Latest(), show)
	if ctx.Err() != nil {
		fmt.Fprintf(os.Stderr, "\ndetached at cursor %d; the run continues\n", view.Cursor)
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "\noutcome=%s\n", view.Result.Outcome)
	return nil
}

func show(f client.Frame) error {
	if f.Snapshot != nil {
		fmt.Print(f.Snapshot.Text) // a screen would replace what it shows
		return nil
	}
	switch f.Event.Kind {
	case client.EventText:
		fmt.Print(f.Event.Text)
	case client.EventTool:
		fmt.Fprintf(os.Stderr, "\n[%s %s]\n", f.Event.Tool.Name, f.Event.Tool.Phase)
	}
	return nil
}
