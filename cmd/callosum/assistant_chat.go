package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func assistantChatShow(id string, out, errOut io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
	defer cancel()
	view, err := hostRuntime().ReadAssistantChat(ctx, id)
	if err != nil {
		return shown(err, errOut)
	}
	return writeJSON(view, out, errOut)
}

func assistantChatCommand(c assistantChatArgs, out, errOut io.Writer) int {
	target := choice{upstream: assistantValue(c.Upstream), model: assistantValue(c.Model), effort: assistantValue(c.Effort)}
	var attachments attachFlags
	for _, path := range c.Attach {
		if err := attachments.Set(path); err != nil {
			_, _ = fmt.Fprintln(errOut, "callosum: could not resolve attachment path")
			return 2
		}
	}
	_, code := localAgentChat(hostRuntime(), "", c.ID, c.Message, runtime.AgentRunOptions{
		Model: target.request(inference.Budget{}), Skill: skillFlags(c.Skill).single(), Attachments: attachments, Questions: c.Questions || os.Getenv("CALLOSUM_INTERACTIVE_QUESTIONS") == "1",
	}, 0, out, errOut)
	return code
}
