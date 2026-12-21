package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func assistantChatCommand(sub string, args []string, out, errOut io.Writer) int {
	usage := `Usage: callosum assistant chat-show ID`
	arity := 1
	flags := flag.NewFlagSet("callosum assistant "+sub, flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Parse errors may echo a private argument.
	var model string
	if sub == "chat" {
		usage = `Usage: callosum assistant chat [--model M] ID "message"`
		arity = 2
		flags.StringVar(&model, "model", "", "")
	}
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return printText(out, usage)
	}
	pos := flags.Args()
	if err != nil || len(pos) != arity || blank(pos) || (flags.NFlag() != 0 && strings.TrimSpace(model) == "") {
		_, _ = fmt.Fprintln(errOut, usage)
		return 2
	}

	rt := runtimeIn(dataDir(), "")
	if sub == "chat-show" {
		ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
		defer cancel()
		view, err := rt.ReadAssistantChat(ctx, pos[0])
		if err != nil {
			return shown(err, errOut)
		}
		return writeJSON(view, out, errOut)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, defaultTimeout)
	defer cancel()
	return streamRun(ctx, func(ctx context.Context, observe func(runtime.Event)) (inference.Result, error) {
		return rt.AssistantChat(ctx, pos[0], pos[1], runtime.AgentRunOptions{
			Model: choice{model: model}.request(inference.Budget{}), Observe: observe,
		})
	}, out, errOut)
}
