// Command external-client is a program outside the Callosum module that sends
// one prompt to the host of a workspace and streams the reply.
//
//	external-client [flags] PROMPT
//	external-client [flags] -list | -models
//
// Ctrl-C detaches; the run continues on the host. With -start CALLOSUM, the
// absolute path of the callosum command, a missing host is started and stays.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/client"
)

const callTimeout = 60 * time.Second

type options struct {
	host                    client.Options
	start                   string
	conversation, requestID string
	ask, list, models       bool
	prompt                  string
}

func main() {
	var o options
	flag.StringVar(&o.host.Workspace, "workspace", ".", "directory whose host to use")
	flag.StringVar(&o.host.Socket, "socket", "", "socket of a host started with --socket")
	flag.StringVar(&o.start, "start", "", "callosum executable that starts a missing host")
	flag.StringVar(&o.conversation, "conversation", "", "conversation to continue")
	flag.StringVar(&o.requestID, "request-id", client.NewRequestID(), "ID that makes a resend safe")
	flag.BoolVar(&o.ask, "ask", false, "let the run ask questions, answered on stdin")
	flag.BoolVar(&o.list, "list", false, "list the workspace's saved conversations")
	flag.BoolVar(&o.models, "models", false, "list the models to choose from")
	flag.Parse()
	o.prompt = flag.Arg(0)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, o); err != nil {
		fmt.Fprintln(os.Stderr, "external-client:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, o options) error {
	call, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	c, err := open(call, o)
	if err != nil {
		return err
	}
	defer c.Close()
	switch {
	case o.list:
		return list(call, c)
	case o.models:
		return models(call, c)
	}

	started, err := c.Start(call, client.StartRequest{
		RequestID: o.requestID, Prompt: o.prompt, ConversationID: o.conversation, Questions: o.ask,
	})
	if err != nil {
		var refused *client.Error
		if errors.As(err, &refused) || errors.Is(err, client.ErrUnavailable) {
			return err
		}
		return fmt.Errorf("%w; the run may have started, resend with -request-id %s", err, o.requestID)
	}
	fmt.Fprintf(os.Stderr, "conversation=%s run=%s duplicate=%t\n",
		started.Run.ConversationID, started.Run.RunID, started.Duplicate)
	return follow(ctx, c, started.Run.RunID)
}

func open(ctx context.Context, o options) (*client.Client, error) {
	if o.start == "" {
		c, err := client.Open(ctx, o.host)
		if errors.Is(err, client.ErrUnavailable) {
			err = fmt.Errorf("%w; start one with callosum host serve, or pass -start", err)
		}
		return c, err
	}
	c, started, err := client.OpenOrStart(ctx, client.LaunchOptions{Options: o.host, Executable: o.start})
	if started {
		fmt.Fprintf(os.Stderr, "started a host, process %d\n", c.Host().PID)
	}
	return c, err
}

func list(ctx context.Context, c *client.Client) error {
	var opts client.ConversationsOptions
	for {
		page, err := c.ListConversations(ctx, opts)
		if err != nil {
			return err
		}
		for _, s := range page.Conversations {
			fmt.Printf("%s\t%s\t%s\n", s.ID, s.State, s.Title)
		}
		if opts.After = page.Next; opts.After == "" {
			return nil
		}
	}
}

func models(ctx context.Context, c *client.Client) error {
	catalog, err := c.Models(ctx)
	if err != nil {
		return err
	}
	for _, m := range catalog.Models {
		fmt.Printf("%s\t%s\t%s\n", m.Upstream, m.ID, strings.Join(m.Efforts, ","))
	}
	for _, f := range catalog.Failures {
		fmt.Fprintf(os.Stderr, "%s: %s\n", f.Upstream, f.Message)
	}
	if catalog.Error != "" {
		return errors.New(catalog.Error)
	}
	return nil
}

func follow(ctx context.Context, c *client.Client, runID string) error {
	var state client.RunState
	asked := map[string]bool{}
	err := c.Track(ctx, runID, &state, func(f client.Frame) error {
		show(f)
		// The state, unlike the frame, also shows a question asked before
		// this program attached.
		for _, op := range state.Tools {
			if op.Name == client.AskUserTool && op.Phase == client.ToolStarted && !asked[op.OperationID] {
				asked[op.OperationID] = true
				go answer(ctx, c, runID)
			}
		}
		return nil
	})
	if ctx.Err() != nil {
		fmt.Fprintf(os.Stderr, "\ndetached at cursor %d; the run continues\n", state.Cursor)
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "\noutcome=%s tools=%d\n", state.Result.Outcome, len(state.Tools))
	return nil
}

func show(f client.Frame) {
	switch {
	case f.Snapshot != nil:
		fmt.Print(f.Snapshot.Text) // a screen would replace what it shows
	case f.Event.Kind == client.EventText:
		fmt.Print(f.Event.Text)
	case f.Event.Kind == client.EventTool:
		fmt.Fprintf(os.Stderr, "\n[%s %s]\n", f.Event.Tool.Name, f.Event.Tool.Phase)
	}
}

// answer shows the waiting question and sends a line of stdin: an option ID or
// free text.
func answer(ctx context.Context, c *client.Client, runID string) {
	q, err := c.AwaitQuestion(ctx, runID)
	if err != nil {
		return // the run ended, or the program did
	}
	fmt.Fprintln(os.Stderr, q.Text)
	for _, o := range q.Options {
		fmt.Fprintf(os.Stderr, "  %s: %s\n", o.ID, o.Label)
	}
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	reply := client.Answer{Custom: strings.TrimSpace(line)}
	for _, o := range q.Options {
		if o.ID == reply.Custom {
			reply = client.Answer{OptionID: o.ID}
		}
	}
	if err = c.Answer(ctx, q.ID, reply); err != nil {
		fmt.Fprintln(os.Stderr, "not answered:", err)
	}
}
