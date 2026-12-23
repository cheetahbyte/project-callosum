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
	var target choice
	var skills skillFlags
	var attachments attachFlags
	var questions bool
	if sub == "chat" {
		usage = `Usage: callosum assistant chat [--upstream U] [--model M] [--effort E] [--skill NAME] [--attach FILE]... ID "message"`
		arity = 2
		flags.StringVar(&target.upstream, "upstream", "", "")
		flags.StringVar(&target.model, "model", "", "")
		flags.StringVar(&target.effort, "effort", "", "")
		flags.Var(&skills, "skill", "")
		flags.Var(&attachments, "attach", "")
		flags.BoolVar(&questions, "questions", false, "")
	}
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return printText(out, usage)
	}
	blankFlag := false
	flags.Visit(func(f *flag.Flag) { blankFlag = blankFlag || strings.TrimSpace(f.Value.String()) == "" })
	pos := flags.Args()
	if err != nil || len(pos) != arity || blank(pos) || blankFlag || len(skills) > 1 {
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
			Model: target.request(inference.Budget{}), Skill: skills.single(), Attachments: attachments, Observe: observe, Questions: questions || os.Getenv("CALLOSUM_INTERACTIVE_QUESTIONS") == "1",
		})
	}, out, errOut)
}
