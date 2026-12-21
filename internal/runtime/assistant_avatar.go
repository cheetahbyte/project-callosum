package runtime

import (
	"context"
	"hash/fnv"
	"regexp"
	"slices"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// AssistantAvatar is an assistant's look: a bot-mascot shape, material and hex color.
type AssistantAvatar = history.AssistantAvatar

var (
	// AvatarShapes are the built-in shapes of the pinned bot-mascot renderer.
	AvatarShapes = []string{"chat", "controller", "barbell", "lightbulb", "mug", "sprout", "watering-can"}
	// AvatarMaterials are its surface materials.
	AvatarMaterials = []string{"flat", "fluffy", "glass", "matte", "metal", "soft"}
	avatarColors    = []string{"#ff6a1a", "#3b82f6", "#10b981", "#a855f7", "#f59e0b", "#ec4899", "#14b8a6"}
	hexColor        = regexp.MustCompile(`^#[0-9a-f]{6}$`)
)

// SetAssistantAvatar saves an active assistant's look. It starts nothing.
func (rt *Runtime) SetAssistantAvatar(ctx context.Context, assistantID string, a AssistantAvatar) error {
	switch {
	case !slices.Contains(AvatarShapes, a.Shape):
		return &inference.InputError{Field: "shape", Message: "unknown avatar shape"}
	case !slices.Contains(AvatarMaterials, a.Material):
		return &inference.InputError{Field: "material", Message: "unknown avatar material"}
	case !hexColor.MatchString(a.Color):
		return &inference.InputError{Field: "color", Message: "a color is #rrggbb in lowercase hex"}
	}
	store, err := rt.openStore(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	return store.SetAssistantAvatar(ctx, assistantID, a)
}

// defaultAvatar is stable for an ID, so every client shows the same look before one is chosen.
func defaultAvatar(assistantID string) AssistantAvatar {
	h := fnv.New32a()
	_, _ = h.Write([]byte(assistantID))
	n := uint64(h.Sum32())
	return AssistantAvatar{
		Shape:    AvatarShapes[n%uint64(len(AvatarShapes))],
		Material: "soft",
		Color:    avatarColors[(n/7)%uint64(len(avatarColors))],
	}
}

func (rt *Runtime) assistantAvatars(ctx context.Context) (map[string]AssistantAvatar, error) {
	store, err := rt.openStore(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	return store.AssistantAvatars(ctx)
}

func avatarItem(assistantID string, chosen map[string]AssistantAvatar) AvatarItem {
	if a, ok := chosen[assistantID]; ok {
		return AvatarItem{Shape: a.Shape, Material: a.Material, Color: a.Color, Chosen: true}
	}
	a := defaultAvatar(assistantID)
	return AvatarItem{Shape: a.Shape, Material: a.Material, Color: a.Color}
}
