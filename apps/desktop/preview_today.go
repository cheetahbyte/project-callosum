//go:build preview

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const previewRelease = "Prepare the Voice Notes beta invitation."

var previewReports = []struct{ title, problem, kind, workaround, suggestion string }{
	{"Restore the last recording after a crash", "I had to reopen the project to find a recovered recording.", "user", "Opened the recovery folder from the project menu.", "Link directly to the recovered recording from the notification."},
	{"Check links in the onboarding guide", "The preview server already occupied port 4173.", "agent", "Ran the link checker on a free port.", "Let each checkout choose an available port."},
	{"Verify offline transcription", "The offline model was missing from the test checkout.", "agent", "Used the cached model from the shared test directory.", "Check for the model before starting the test suite."},
}

func dailyReply(text string) string {
	if strings.Contains(text, previewRelease) {
		return `{"role":"assistant","blocks":[{"type":"text","text":"The invitation is drafted. I need your decision on the audience."},{"type":"tool_call","callId":"audience","name":"ask_user","args":{"question":"Who should receive the Voice Notes beta?","options":[{"id":"beta","label":"Invite beta testers","preview":"Prepare a draft for the 24 testers who opted in."},{"id":"team","label":"Keep it internal","preview":"Prepare a draft for the team only."}],"recommended":"beta","reason":"Everyone on the beta list opted in. This demo never sends email."}}],"stopReason":"tool_calls"}`
	}
	for _, report := range previewReports {
		if text == report.title {
			args, _ := json.Marshal(map[string]string{"problem": report.problem, "kind": report.kind, "workaround": report.workaround, "suggestion": report.suggestion})
			return fmt.Sprintf(`{"role":"assistant","blocks":[{"type":"text","text":%q},{"type":"tool_call","callId":"report","name":"report_feedback","args":%s}],"stopReason":"tool_calls"}`, report.problem, args)
		}
	}
	return ""
}

func seedToday(ctx context.Context, b *backend, projects []string) error {
	for _, project := range projects {
		if err := previewGit(ctx, project, "init", "-q", "-b", "main"); err != nil {
			return err
		}
		if err := previewGit(ctx, project, "commit", "--allow-empty", "-qm", "Initial demo project"); err != nil {
			return err
		}
	}
	for i, report := range previewReports {
		rt := b.runtime(projects[i%len(projects)])
		if _, err := rt.Run(ctx, runtime.Request{Name: report.title, Prompt: report.title}, nil); err != nil {
			return err
		}
	}
	rt := b.runtime(b.home)
	assistant, err := rt.CreateAssistant(ctx, "Mira")
	if err != nil {
		return err
	}
	owner, _, err := b.host(ctx, b.home, "")
	if err != nil {
		return err
	}
	defer owner.CloseIdleConnections()
	if _, err = owner.LocalChat(ctx, wire.LocalChatRequest{RequestID: "beta-invite", AssistantID: assistant.ID, Prompt: previewRelease, Questions: true}); err != nil {
		return err
	}
	c, _, err := b.host(ctx, projects[0], "")
	if err != nil {
		return err
	}
	defer c.CloseIdleConnections()
	_, err = c.Start(ctx, wire.StartRequest{RequestID: "benchmark", Prompt: previewRun, Name: "Benchmark 100 voice notes"})
	return err
}
