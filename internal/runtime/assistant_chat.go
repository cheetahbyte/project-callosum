package runtime

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/requestid"
)

// AssistantChatRequestPrefix namespaces the request IDs of assistants' main chats.
const AssistantChatRequestPrefix = "assistant-chat:"

// ChatWorkError reports that project work an assistant's chat turn started
// did not complete. The turn itself completed and is saved.
type ChatWorkError struct{ Err error }

func (e *ChatWorkError) Error() string { return e.Err.Error() }

// Unwrap returns what went wrong with the work.
func (e *ChatWorkError) Unwrap() error { return e.Err }

// ReadAssistantChat returns the active assistant's transcript without opening
// a workspace or contacting a model. An unused chat has no ID and no turns.
func (rt *Runtime) ReadAssistantChat(ctx context.Context, assistantID string) (ConversationView, error) {
	store, err := rt.openStore(ctx)
	if err != nil {
		return ConversationView{}, err
	}
	defer func() { _ = store.Close() }()
	id, workspace, err := store.AssistantChatTarget(ctx, assistantID)
	if err != nil {
		return ConversationView{}, err
	}
	if id == "" {
		return ConversationView{Version: ReadVersion, Turns: []TurnItem{}}, nil
	}
	view, err := readConversation(ctx, store, workspace, id)
	if err != nil {
		return view, err
	}
	works, err := store.AssistantChatWorks(ctx, assistantID)
	if err != nil {
		return ConversationView{}, err
	}
	bySource := make(map[string][]ProjectWorkItem, len(works))
	for _, w := range works {
		bySource[w.SourceRunID] = append(bySource[w.SourceRunID], ProjectWorkItem{
			ProjectID: w.ProjectID, ProjectName: w.ProjectName, Workspace: w.Workspace, ConversationID: w.ConversationID, RunID: w.RunID, Outcome: w.Outcome,
		})
	}
	for i := range view.Turns {
		view.Turns[i].ProjectWork = bySource[view.Turns[i].RunID]
	}
	return view, nil
}

// ErrAttachmentNotFound reports that a turn has no saved file at a position,
// or no longer has it as it was sent.
var ErrAttachmentNotFound = errors.New("no such saved attachment")

// ReadAssistantChatAttachment returns the content of a file sent with one
// turn of an active assistant's main chat: its exact run ID and the file's
// zero-based position in that turn. Callers never name a path.
func (rt *Runtime) ReadAssistantChatAttachment(ctx context.Context, assistantID, runID string, index int) ([]byte, error) {
	store, err := rt.openStore(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	id, workspace, err := store.AssistantChatTarget(ctx, assistantID)
	if err != nil {
		return nil, err
	}
	if id == "" {
		return nil, ErrAttachmentNotFound
	}
	_, turns, err := store.Transcript(ctx, workspace, id)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(turns, func(t history.TranscriptTurn) bool { return t.RunID == runID })
	if i < 0 || index < 0 || index >= len(turns[i].Attachments) {
		return nil, ErrAttachmentNotFound
	}
	data, err := store.ReadAttachment(turns[i].Attachments[index])
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrAttachmentNotFound, err)
	}
	return data, nil
}

// AssistantChatOwner returns the assistant whose main chat conversationID
// is, or "" when it is another conversation.
func (rt *Runtime) AssistantChatOwner(ctx context.Context, conversationID string) (string, error) {
	store, err := rt.openStore(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = store.Close() }()
	return store.AssistantChatOwner(ctx, conversationID)
}

// AssistantChat sends a durable turn to an active assistant by stable ID.
// First acceptance creates its conversation. Cancelling ctx stops the turn.
// A deadline is optional. Progress is sent to opt.Observe.
// Workspace tools start in the assistant's private data directory, not the
// caller's checkout or home. As with Run, native shell access is not sandboxed.
// Work the turn requests with start_work runs after it completes, in each
// project's checkout, and is reported back in this chat (see 0059). When only
// that work fails, the completed turn is returned with a *ChatWorkError.
func (rt *Runtime) AssistantChat(ctx context.Context, assistantID, message string, opt AgentRunOptions) (inference.Result, error) {
	requestID, err := agentRunID(opt.ID, message)
	if err != nil {
		return inference.Result{}, err
	}
	store, err := rt.openStore(ctx)
	if err != nil {
		return inference.Result{}, err
	}
	id, savedWorkspace, err := store.AssistantChatTarget(ctx, assistantID)
	var projects []history.AssistantProject
	var assistant history.AssistantView
	if err == nil && opt.Questions {
		assistant, err = store.ViewAssistant(ctx, assistantID)
	}
	if err == nil {
		projects, err = store.AssistantProjects(ctx, assistantID)
	}
	_ = store.Close()
	if err != nil {
		return inference.Result{}, err
	}
	workspace, err := assistantChatWorkspace(rt.opt.DataDir, assistantID)
	if err != nil {
		return inference.Result{}, err
	}
	if savedWorkspace != "" && savedWorkspace != workspace {
		return inference.Result{}, fmt.Errorf("assistant chat workspace changed: %w", ErrWorkspace)
	}
	options := rt.opt
	opt.continuationOwner, _ = rt.Workspace()
	options.Workspace = workspace
	chat := New(options)
	// The model chosen for the Soma connection or its account applies from the
	// next message on, not only to new chats. Resending a message after that
	// choice changed is refused as a reused request ID; it never starts a
	// second turn.
	opt.Model = chat.connectedTarget(ctx, opt.Model)
	starts := &chatWorkStarts{projects: projects}
	control := &codingChatControl{rt: chat, assistant: assistantID}
	var source *Accepted
	result, err := chat.Run(ctx, Request{
		Prompt: message, Model: opt.Model, RequestID: AssistantChatRequestPrefix + requestID,
		assistantProfileID: assistantID, chatMCPAssistantID: assistantID,
		Conversation: id, NextTurn: id != "", ExpectedRunID: opt.ExpectedRunID, assistantChatID: assistantID,
		questionRoute:          questionRoute{opt.Questions, "", assistant.Assistant.Name, ""},
		assistantChatStartWork: starts.request, assistantChatControl: control.call, Skills: opt.chatSkills(), Attachments: opt.Attachments,
	}, func(e Event) {
		if e.Kind == EventAccepted && e.ParentRunID == "" && source == nil {
			source = e.Accepted
		}
		if opt.Observe != nil {
			opt.Observe(e)
		}
	})
	pending := starts.list()
	if err != nil || result.Outcome != inference.OutcomeCompleted || (len(pending) == 0 && len(control.pending) == 0) || source == nil {
		return result, err
	}
	if opt.Observe != nil {
		settled := result
		opt.Observe(Event{Kind: EventAssistantChatSettled, RunID: source.RunID, Result: &settled})
	}
	// The work's request IDs are the runtime's, not the paired client's, so
	// they carry no client scope.
	if err := chat.launchAssistantChatWork(requestid.WithScope(ctx, ""), assistantID, *source, pending, control, opt); err != nil {
		return result, &ChatWorkError{Err: err}
	}
	return result, nil
}

func assistantChatWorkspace(dataDir, assistantID string) (string, error) {
	// Never use a caller-supplied path segment, even if a malformed ID is
	// present in storage. Runtime-created IDs are 16 bytes encoded as hex.
	if bytes, err := hex.DecodeString(assistantID); err != nil || len(bytes) != 16 {
		return "", fmt.Errorf("invalid assistant identity for chat: %w", ErrWorkspace)
	}
	base, err := filepath.EvalSymlinks(dataDir)
	if err != nil {
		return "", fmt.Errorf("cannot resolve assistant chat data directory: %w", ErrWorkspace)
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return "", fmt.Errorf("cannot open assistant chat data directory: %w", ErrWorkspace)
	}
	defer func() { _ = root.Close() }()
	rel := filepath.Join(history.AssistantDir, assistantID)
	for _, dir := range []string{history.AssistantDir, rel} {
		if err := root.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("cannot create private assistant chat workspace: %w", ErrWorkspace)
		}
		info, err := root.Lstat(dir)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
			return "", fmt.Errorf("assistant chat workspace must be a private directory, not a symlink: %w", ErrWorkspace)
		}
	}
	return filepath.Join(base, rel), nil
}
