package history

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLegacyAvatarSurvivesSchemaUpgrade(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	s, err := openWith(ctx, dir, migrations[:28])
	must(t, err)
	ada := oldAssistant(t, s, "ada")
	preset := AssistantAvatar{Shape: "chat", Material: "glass", Color: "#123456"}
	_, err = s.db.ExecContext(ctx, `INSERT INTO assistant_avatars (assistant_id, shape, material, color) VALUES (?, ?, ?, ?)`, ada.ID, preset.Shape, preset.Material, preset.Color)
	must(t, err)
	closeStore(t, s)
	s = open(t, dir)
	got, ok, err := s.LegacyAvatar(ctx, ada.ID)
	must(t, err)
	if !ok || got != preset {
		t.Fatalf("upgraded preset changed: %+v", got)
	}
}

func TestAvatarFilesPreserveExistingEditsAndRefuseLinks(t *testing.T) {
	ctx := t.Context()
	s := open(t, t.TempDir())
	ada, err := s.CreateAssistant(ctx, "ada")
	must(t, err)
	must(t, s.SaveAvatarFile(ctx, ada.ID, "first"))
	if err = s.SeedAvatarFile(ada.ID, "legacy"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("seed replaced live file: %v", err)
	}
	must(t, s.SaveAvatarFile(ctx, ada.ID, "second"))
	must(t, s.CacheAvatarFile(ctx, ada.ID, "first"))
	snapshot, err := s.ReadAvatarSnapshot(ada.ID)
	must(t, err)
	if snapshot != "second" {
		t.Fatalf("a stale reader replaced the snapshot: %q", snapshot)
	}
	path := s.assistantPath(ada.ID, AvatarFile)
	target := filepath.Join(t.TempDir(), AvatarFile)
	must(t, os.WriteFile(target, []byte("not ours"), 0o600))
	must(t, os.Remove(path))
	must(t, os.Symlink(target, path))
	if _, err = s.ReadAvatarFile(ada.ID); !errors.Is(err, ErrAssistantFile) {
		t.Fatalf("read followed a link: %v", err)
	}
	must(t, s.SaveAvatarFile(ctx, ada.ID, "replacement"))
	got, err := os.ReadFile(target) // #nosec G304 -- target is in a test-owned temporary directory.
	must(t, err)
	if string(got) != "not ours" {
		t.Fatalf("write followed a link: %s", got)
	}
}

func TestLegacyAvatarKeepsV2Fields(t *testing.T) {
	ctx := t.Context()
	s := open(t, t.TempDir())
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
	definition, err := json.Marshal(want.Custom)
	must(t, err)
	_, err = s.db.ExecContext(ctx, `INSERT INTO assistant_avatars (assistant_id, shape, material, color, custom_definition) VALUES (?, ?, ?, ?, ?)`, ada.ID, want.Shape, want.Material, want.Color, string(definition))
	must(t, err)
	got, ok, err := s.LegacyAvatar(ctx, ada.ID)
	must(t, err)
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("legacy v2 avatar: %+v", got.Custom)
	}
}
