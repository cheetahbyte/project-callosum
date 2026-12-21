package runtime

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/cheetahbyte/project-callosum/internal/inference"
)

const assistantChatDir = "assistant-chats"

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
	return readConversation(ctx, store, workspace, id)
}

// AssistantChat sends a durable turn to an active assistant by stable ID.
// First acceptance creates its conversation. Like Run, ctx must have a
// deadline and cancelling it stops the turn. Progress is sent to opt.Observe.
// Workspace tools start in the assistant's private data directory, not the
// caller's checkout or home. As with Run, native shell access is not sandboxed.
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
	options.Workspace = workspace
	chat := New(options)
	return chat.Run(ctx, Request{
		Prompt: message, Model: opt.Model, RequestID: "assistant-chat:" + requestID,
		assistantProfileID: assistantID, chatMCPAssistantID: assistantID,
		Conversation: id, NextTurn: id != "", ExpectedRunID: opt.ExpectedRunID, assistantChatID: assistantID,
	}, opt.Observe)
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
	rel := filepath.Join(assistantChatDir, assistantID)
	for _, dir := range []string{assistantChatDir, rel} {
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
