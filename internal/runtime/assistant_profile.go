package runtime

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// AssistantProfile is the assistant's description and instructions from its
// SOUL.md. Skills stays empty for clients that still expect the field.
type AssistantProfile = history.AssistantProfile

func (rt *Runtime) AssistantProfile(ctx context.Context, id string) (AssistantProfile, error) {
	s, err := rt.openStore(ctx)
	if err != nil {
		return AssistantProfile{}, err
	}
	defer func() { _ = s.Close() }()
	return s.AssistantProfile(ctx, id)
}

func (rt *Runtime) SetAssistantProfile(ctx context.Context, id string, p AssistantProfile) error {
	if !utf8.ValidString(p.Instructions) || strings.ContainsRune(p.Instructions, 0) {
		return &inference.InputError{Field: "instructions", Message: "assistant instructions must be UTF-8 text without NUL bytes"}
	}
	if len(p.Skills) > 0 {
		return &inference.InputError{Field: "skills", Message: "assistants use every available skill on demand; leave skills empty"}
	}
	s, err := rt.openStore(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	return s.SetAssistantProfile(ctx, id, p)
}
