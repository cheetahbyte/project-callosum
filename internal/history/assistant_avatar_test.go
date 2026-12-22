package history

import "testing"

func TestAssistantAvatarUpgradeAndReplacement(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, err := openWith(ctx, dir, migrations[:28])
	must(t, err)
	ada, err := s.CreateAssistant(ctx, "ada")
	must(t, err)
	other, err := s.CreateAssistant(ctx, "other")
	must(t, err)
	preset := AssistantAvatar{Shape: "chat", Material: "glass", Color: "#123456"}
	// Seed a preset in the last released schema, without using the new upsert.
	_, err = s.db.ExecContext(ctx, `INSERT INTO assistant_avatars (assistant_id, shape, material, color) VALUES (?, ?, ?, ?)`, other.ID, preset.Shape, preset.Material, preset.Color)
	must(t, err)
	closeStore(t, s)
	s = open(t, dir)
	custom := AssistantAvatar{Shape: "custom", Material: "soft", Color: "#abcdef", Custom: &CustomAvatar{
		Name: "Cloud", Body: AvatarBody{Path: "M20 20L80 20L80 80L20 80Z"}, Eyes: AvatarEyes{X: 50, Y: 50, Spacing: 18, Scale: 1.1},
	}}
	must(t, s.SetAssistantAvatar(ctx, ada.ID, custom))
	closeStore(t, s)
	s = open(t, dir)
	got, err := s.AssistantAvatars(ctx)
	must(t, err)
	if a := got[ada.ID]; a.Shape != "custom" || a.Custom == nil || *a.Custom != *custom.Custom || a.Material != custom.Material || a.Color != custom.Color {
		t.Fatalf("reopened custom: %+v", a)
	}
	if got[other.ID] != preset {
		t.Fatalf("upgraded preset changed: %+v", got[other.ID])
	}
	must(t, s.SetAssistantAvatar(ctx, ada.ID, preset))
	closeStore(t, s)
	s = open(t, dir)
	got, err = s.AssistantAvatars(ctx)
	must(t, err)
	if got[ada.ID] != preset {
		t.Fatalf("preset replacement kept old geometry: %+v", got[ada.ID])
	}
}
