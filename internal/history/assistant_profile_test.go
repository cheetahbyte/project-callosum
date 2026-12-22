package history

import (
	"errors"
	"slices"
	"testing"
)

func TestAssistantProfilesUpgradeExistingAssistantIdentities(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	old, err := openWith(ctx, dir, migrations[:23])
	must(t, err)
	a, b := oldAssistant(t, old, "ada"), oldAssistant(t, old, "archived")
	// The current archive check also queries standalone chats, absent in v23.
	_, err = old.db.ExecContext(ctx, `UPDATE assistants SET archived_at = created_at WHERE id = ?`, b.ID)
	must(t, err)
	closeStore(t, old)

	s := open(t, dir)
	if _, err = s.MigrateAssistantFiles(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := s.AssistantProfile(ctx, a.ID)
	must(t, err)
	if got.Instructions != "" || len(got.Skills) != 0 {
		t.Fatalf("upgraded assistant profile: %+v", got)
	}
	if _, err = s.AssistantProfile(ctx, b.ID); !errors.Is(err, ErrAssistantArchived) {
		t.Fatalf("upgraded archived assistant profile: %v", err)
	}
	want := AssistantProfile{Instructions: "Profile text", Skills: []string{"tidy", "review"}}
	must(t, s.SetAssistantProfile(ctx, a.ID, want))
	got, err = s.AssistantProfile(ctx, a.ID)
	must(t, err)
	if got.Instructions != want.Instructions || !slices.Equal(got.Skills, want.Skills) {
		t.Fatalf("profile = %+v, want %+v", got, want)
	}
}
