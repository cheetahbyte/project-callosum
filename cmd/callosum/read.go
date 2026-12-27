package main

import (
	"context"
	"encoding/json"
	"io"

	"github.com/cheetahbyte/project-callosum/internal/desktop"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// readJSON writes one client view as a JSON object and a newline. A
// read failure writes nothing to out and is reported on errOut as for
// resume and history.
func readJSON(rt *runtime.Runtime, args []string, out, errOut io.Writer) int {
	if args[0] == "screenshot" {
		return readScreenshot(args[1], args[2], out, errOut) //nolint:gosec // G602: validRead admits screenshot only with two IDs
	}
	ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
	defer cancel()
	var view any
	var err error
	var argument string
	if len(args) > 1 {
		argument = args[1]
	}
	switch args[0] {
	case "project-agent-chats":
		view, err = rt.ReadProjectAgentChats(ctx)
	case "project-agents":
		view, err = rt.ReadProjectAgents(ctx)
	case "projects":
		view, err = rt.ReadProjects(ctx)
	case "today":
		view, err = rt.ReadToday(ctx)
	case "feedback":
		view, err = rt.ReadFeedback(ctx, argument)
	case "workspace-cleanup":
		view, err = rt.ReadWorkspaceCleanup(ctx)
	case "threads":
		view, err = rt.ReadThreads(ctx)
	case "conversations":
		view, err = rt.ReadConversations(ctx)
	case "conversation":
		view, err = rt.ReadConversation(ctx, argument)
	case "timeline":
		view, err = rt.ReadTimeline(ctx)
	case "run":
		view, err = rt.ReadRun(ctx, argument)
	case "changes":
		view, err = rt.ReadChanges(ctx, argument)
	case "inbox":
		view, err = rt.ReadInbox(ctx)
	case "decision":
		view, err = rt.ReadDecision(ctx, argument)
	case "skills":
		view = rt.ReadSkills(argument == "--user-only")
	case "readiness":
		view = rt.ReadReadiness()
	case "screenshots":
		view, err = desktop.ListEvidence(dataDir(), argument)
	case "assistants":
		view, err = rt.ReadAssistants(ctx)
	case "assistant":
		view, err = rt.ReadAssistant(ctx, argument)
	}
	if err == nil {
		var data []byte
		if data, err = json.Marshal(view); err == nil {
			if _, werr := out.Write(append(data, '\n')); werr != nil {
				err = errWrite
			}
		}
	}
	return shown(err, errOut)
}

// validRead reports whether args (after read) name a read view.
func validRead(args []string) bool {
	switch {
	case len(args) == 1:
		switch args[0] {
		case "project-agent-chats", "project-agents", "projects", "threads", "conversations", "timeline", "assistants", "inbox", "readiness", "skills", "today", "feedback", "workspace-cleanup":
			return true
		}
	case len(args) == 2:
		if args[0] == "skills" {
			return args[1] == "--user-only"
		}
		return args[0] == "feedback" || args[0] == "conversation" || args[0] == "run" || args[0] == "changes" || args[0] == "assistant" || args[0] == "decision" || args[0] == "screenshots"
	case len(args) == 3:
		return args[0] == "screenshot"
	}
	return false
}
