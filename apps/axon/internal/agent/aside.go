package agent

import (
	"context"
	"errors"
	"strings"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

// asideInstruction precedes a side question in the one request that answers it.
const asideInstruction = "Side question from the user, apart from the task above, which continues without seeing it. Answer it briefly from the conversation so far. Do not call tools: none will run."

// Aside answers question once, with the current model, from a snapshot of
// the conversation as the next request would see it. Tool specs are sent
// unchanged so the request shares the main one's prefix, but no tool runs.
// Neither the question nor the answer is added to the session; only the
// request's usage is recorded and returned. Safe to call while a run is
// active.
func (a *Agent) Aside(ctx context.Context, question string) (string, core.Usage, error) {
	m := a.Model()
	tools, sessionID := a.specs(), a.o.Log.ID()
	if h, ok := m.Provider.(core.ConversationHolder); ok && h.HoldsConversation() {
		// A tool-less request takes the provider's independent one-shot path
		// instead of the held conversation, and an empty session id leaves
		// that conversation's state, failed streams included, untouched.
		tools, sessionID = nil, ""
	}
	var epoch string
	if e, ok := a.o.Log.LastCompaction(); ok {
		epoch = e.ID
	}
	req := core.Request{
		Epoch:     epoch,
		Model:     m.ID,
		System:    a.o.System(),
		Messages:  asideMessages(a.o.Log.Messages(), question),
		Tools:     tools,
		Thinking:  m.Thinking,
		SessionID: sessionID,
		LoadBlob:  a.o.Log.Blobs().Get,
	}
	reply, err := Stream(ctx, m.Provider, req, nil)
	var usage core.Usage
	if reply.Usage != nil {
		usage = *reply.Usage
		_ = a.o.Log.Append(session.Entry{Kind: session.KindUsage, Source: "btw", Usage: reply.Usage})
	}
	if err != nil {
		return "", usage, err
	}
	text := strings.TrimSpace(reply.Text())
	if text == "" {
		return "", usage, errors.New("the model gave no answer")
	}
	return text, usage, nil
}

// asideMessages is msgs without a trailing tool call that has no result yet,
// since a run may be between a call and its result, followed by the side
// question. msgs is not changed.
func asideMessages(msgs []core.Message, question string) []core.Message {
	n := len(msgs)
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != core.RoleAssistant {
			continue
		}
		calls := toolCalls(msgs[i])
		answered := map[string]bool{}
		for _, r := range msgs[i+1:] {
			if r.Role == core.RoleTool {
				answered[r.CallID] = true
			}
		}
		for _, c := range calls {
			if !answered[c.CallID] {
				n = i
				break
			}
		}
		break
	}
	out := make([]core.Message, n, n+1)
	copy(out, msgs[:n])
	return append(out, userMessage(asideInstruction+"\n\n"+question))
}
