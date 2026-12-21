package terminal

import "context"

// PickerEntry is a display label and detail paired with the exact command argument.
type PickerEntry struct {
	Label, Detail, Value string
}

// PickerSource supplies structured choices without rendering or executing commands.
// A source may return entries alongside an error when discovery is incomplete.
type PickerSource interface {
	PickerModels(ctx context.Context, workspace, conversation string, choice Choice) ([]PickerEntry, error)
	PickerConversations(ctx context.Context, workspace string) ([]PickerEntry, error)
}
