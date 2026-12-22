package runtime

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/skills"
)

// AssistantProfile is the assistant's description and instructions from its
// SOUL.md and the ordered selection of user-home skill names. It does not contain skill file contents.
type AssistantProfile = history.AssistantProfile

// AssistantProfile reads saved settings for an active assistant by stable ID.
// A new assistant has empty settings. Reading does not resolve any skill files
// and does not require a workspace.
func (rt *Runtime) AssistantProfile(ctx context.Context, id string) (AssistantProfile, error) {
	s, err := rt.openStore(ctx)
	if err != nil {
		return AssistantProfile{}, err
	}
	defer func() { _ = s.Close() }()
	return s.AssistantProfile(ctx, id)
}

// SetAssistantProfile replaces instructions and skills of the active assistant
// with this stable ID. A zero profile clears both. The description is edited in
// SOUL.md only. A Revision that is no longer current refuses the save. Every selected skill must be
// usable in the user home when saved; the workspace is never searched.
func (rt *Runtime) SetAssistantProfile(ctx context.Context, id string, p AssistantProfile) error {
	if !utf8.ValidString(p.Instructions) || strings.ContainsRune(p.Instructions, 0) {
		return &inference.InputError{Field: "instructions", Message: "assistant instructions must be UTF-8 text without NUL bytes"}
	}
	if _, err := skills.ActivateUser(rt.opt.UserHome, p.Skills); err != nil {
		return &inference.InputError{Field: "skills", Message: err.Error()}
	}
	s, err := rt.openStore(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	return s.SetAssistantProfile(ctx, id, p)
}
