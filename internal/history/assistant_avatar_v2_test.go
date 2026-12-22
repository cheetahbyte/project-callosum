package history

import (
	"reflect"
	"testing"
)

func TestAssistantAvatarV2ReopensWithEveryField(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	s := open(t, dir)
	ada := oldAssistant(t, s, "ada")
	raise := 0.0
	want := AssistantAvatar{Shape: "custom", Material: "soft", Color: "#a8693f", Custom: &CustomAvatar{
		Version: 2, ID: "bear", Name: "Bear",
		Body: AvatarBody{Path: "M20 20H80V80H20Z"}, Eyes: AvatarEyes{X: 50, Y: 40, Spacing: 18, Scale: 1},
		AvatarDetails: &AvatarDetails{
			Palette:  map[string]string{"body": "#A8693F", "cream": "#fed"},
			Features: []AvatarFeature{{ID: "muzzle", Path: "M40 60H60V70H40Z", Fill: "cream", Raise: &raise}, {ID: "nose", Path: "M45 62H55V66H45Z", Fill: "body"}},
			Mouth:    &AvatarMouth{X: 50, Y: 68, Width: 12},
		},
	}}
	must(t, s.SetAssistantAvatar(ctx, ada.ID, want))
	closeStore(t, s)
	s = open(t, dir)
	got, err := s.AssistantAvatars(ctx)
	must(t, err)
	if !reflect.DeepEqual(got[ada.ID], want) {
		t.Fatalf("reopened avatar: %+v", got[ada.ID].Custom)
	}
}
