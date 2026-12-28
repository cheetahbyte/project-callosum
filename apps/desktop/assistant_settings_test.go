package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func (w *window) configure(name string) {
	w.t.Helper()
	w.shows(name)
	if err := w.RightClick(name); err != nil {
		w.t.Fatal(err)
	}
	if err := w.ChooseMenuItem("Configure…"); err != nil {
		w.t.Fatal(err)
	}
	w.shows("Save Profile")
}

func TestConfigurePairedAssistant(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	local := f.back.runtime(f.back.home)
	if _, err := local.CreateAssistant(ctx, "mini"); err != nil {
		t.Fatal(err)
	}
	b := f.box()
	rt := b.back.runtime(b.back.home)
	project, err := rt.CreateProject(ctx, "Garden")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(b.back.home, ".agents", "skills", "review")
	if err = os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: review\ndescription: Check changes\n---\nReview."), 0o600); err != nil {
		t.Fatal(err)
	}
	w := f.paired(b)
	w.configure("mini on MiniPC")
	w.click("Standing instructions")
	w.Type("Be brief.")
	w.click("review")
	w.snapshot("assistant-profile")
	w.click("Save Profile")
	w.shows("Profile saved")
	w.click("Memory")
	w.click("Assistant memory")
	w.Type("Tea")
	w.click("Save Memory")
	w.shows("Memory saved")
	w.click("Projects")
	w.click("Assign Garden")
	w.shows("Unassign Garden")
	w.click("Avatar")
	w.click("Shape sprout")
	w.click("fluffy")
	w.click("#3b82f6")
	w.click("Save Avatar")
	w.shows("Avatar saved")
	w.snapshot("assistant-avatar")
	w.app.setMode(modeLight)
	w.Resize(820, 520)
	w.snapshot("assistant-compact")
	w.click("Back to app")
	w.shows("mini on MiniPC")
	w.settings("Assistants")
	w.shows("Configure mini on This Mac")
	profile, err := rt.ReadAssistantProfile(ctx, b.id)
	if err != nil || profile.Instructions != "Be brief." || !slices.Equal(profile.Skills, []string{"review"}) {
		t.Fatalf("profile %+v, %v", profile, err)
	}
	d, err := rt.ReadAssistantByID(ctx, b.id)
	if err != nil || d.Memory.Text != "Tea" || len(d.Projects) != 1 || d.Projects[0].ID != project.ID || d.Assistant.Avatar.Shape != "sprout" || d.Assistant.Avatar.Material != "fluffy" || d.Assistant.Avatar.Color != "#3b82f6" || !d.Assistant.Avatar.Chosen {
		t.Fatalf("detail %+v, %v", d, err)
	}
	other, err := local.ReadAssistant(ctx, "mini")
	if err != nil || other.Memory.Text != "" || len(other.Projects) != 0 || other.Assistant.Avatar.Chosen {
		t.Fatalf("local %+v, %v", other, err)
	}
	again := f.open()
	again.configure("mini on MiniPC")
	again.shows("Be brief.")
	if !again.Checked("review") {
		t.Fatal("the selected skill was lost")
	}
	again.click("review")
	again.click("Save Profile")
	again.shows("Profile saved")
	cleared, err := rt.ReadAssistantProfile(ctx, b.id)
	if err != nil || len(cleared.Skills) != 0 {
		t.Fatalf("cleared profile %+v, %v", cleared, err)
	}
	again.click("Memory")
	again.shows("Tea")
	again.click("Projects")
	again.click("Unassign Garden")
	again.shows("Assign Garden")
	after, err := rt.ReadAssistantByID(ctx, b.id)
	if err != nil || len(after.Projects) != 0 {
		t.Fatalf("unassigned %+v, %v", after, err)
	}
}

func TestConfigureAssistantRefusesStaleMemory(t *testing.T) {
	f := newFixture(t)
	id := f.assistant()
	w := f.open()
	w.shows("callo")
	w.settings("Assistants")
	w.click("Configure callo on This Mac")
	w.shows("Save Profile")
	w.click("Memory")
	w.click("Assistant memory")
	w.Type("draft")
	if err := f.back.runtime(f.back.home).Remember(t.Context(), id, "new note"); err != nil {
		t.Fatal(err)
	}
	w.click("Save Memory")
	w.shows("memory has changed")
	w.shows("draft")
	w.click("Reload")
	w.click("Discard changes")
	w.shows("new note")
	w.click("Profile")
	w.click("Standing instructions")
	w.Type("Use Go.")
	w.click("Save Profile")
	w.shows("Profile saved")
	w.click("Memory")
	w.click("Assistant memory")
	w.Type("Also this.")
	w.click("Save Memory")
	w.shows("Memory saved")
	w.click("Back to app")
	w.configure("callo")
	w.shows("Use Go.")
	w.click("Memory")
	w.shows("Also this.")
}

func TestConfigureAssistantDisconnected(t *testing.T) {
	f := newFixture(t)
	b := f.box()
	w := f.paired(b)
	w.configure("mini on MiniPC")
	w.click("Standing instructions")
	w.Type("Keep this draft")
	b.stop()
	w.click("Save Profile")
	w.shows("Could not save")
	w.shows("Keep this draft")
}
