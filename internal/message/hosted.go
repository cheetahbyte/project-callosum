package message

import (
	"context"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

func (s *Slack) hostedSnapshot(ctx context.Context, run string) (wire.Snapshot, error) {
	if run == "" {
		return s.host.Conversation(ctx, s.opts.ConversationID)
	}
	return s.host.Snapshot(ctx, run)
}

func (s *Slack) startPinned(ctx context.Context, id, run, prompt string) (wire.StartResponse, error) {
	return s.host.Start(ctx, wire.StartRequest{
		RequestID: id, Workspace: s.opts.Workspace, ConversationID: s.opts.ConversationID, ExpectedRunID: run, Prompt: prompt,
	})
}

func staleOrBusy(err error) bool {
	return client.IsCode(err, wire.CodeStaleRevision) || client.IsCode(err, wire.CodeConversationBusy)
}
