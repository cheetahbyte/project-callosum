package main

import (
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
	w.shows("Standing instructions")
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
	w := f.paired(b)
	w.configure("mini on MiniPC")
	w.click("Standing instructions")
	w.Type("Be brief.")
	w.snapshot("assistant-profile")
	w.click("Save changes")
	w.shows("Profile saved")
	w.until("the save bar to close", func() bool { return !w.HasText("Save changes") })
	w.click("Memory")
	w.click("Assistant memory")
	w.Type("Tea")
	w.shows("Unsaved changes to Memory")
	w.click("Save changes")
	w.shows("Memory saved")
	w.snapshot("assistant-memory")
	w.click("Projects & tools")
	w.click("Assign Garden")
	w.until("the assignment", func() bool { return w.Checked("Assign Garden") && !w.HasText("Updating…") })
	w.snapshot("assistant-projects")
	w.click("Edit avatar")
	w.click("Shape mug")
	w.click("Cancel")
	w.click("Edit avatar")
	w.click("Shape sprout")
	w.click("Material fluffy")
	w.click("#3b82f6")
	w.snapshot("assistant-avatar")
	w.click("Save avatar")
	w.shows("Avatar saved")
	w.app.setMode(modeLight)
	w.Resize(820, 520)
	w.snapshot("assistant-compact")
	w.click("Back to app")
	w.shows("mini on MiniPC")
	w.settings("Assistants")
	w.shows("Configure mini on This Mac")
	profile, err := rt.ReadAssistantProfile(ctx, b.id)
	if err != nil || profile.Instructions != "Be brief." {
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
	again.click("Memory")
	again.shows("Tea")
	again.click("Projects & tools")
	again.until("the saved assignment", func() bool { return again.Checked("Assign Garden") })
	again.click("Assign Garden")
	again.until("the removal", func() bool { return !again.Checked("Assign Garden") && !again.HasText("Updating…") })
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
	w.shows("Standing instructions")
	w.click("Memory")
	w.click("Assistant memory")
	w.Type("draft")
	if err := f.back.runtime(f.back.home).Remember(t.Context(), id, "new note"); err != nil {
		t.Fatal(err)
	}
	w.click("Save changes")
	w.shows("memory has changed")
	w.shows("draft")
	w.click("More actions")
	w.click("Discard changes and reload")
	w.shows("new note")
	w.click("Profile")
	w.click("Standing instructions")
	w.Type("Use Go.")
	w.click("Save changes")
	w.shows("Profile saved")
	w.click("Memory")
	w.click("Assistant memory")
	w.Type("Also this.")
	w.click("Save changes")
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
	w.click("Save changes")
	w.shows("Could not save or confirm the change. Reload before trying again.")
	w.shows("Keep this draft")
	if w.HasText("/v1/") || w.HasText("connection refused") {
		t.Fatal("the failure shows its transport error")
	}
}

func TestAssistantToggleReturnsWhenTheChangeFails(t *testing.T) {
	f := newFixture(t)
	b := f.box()
	if _, err := b.back.runtime(b.back.home).CreateProject(t.Context(), "Garden"); err != nil {
		t.Fatal(err)
	}
	w := f.paired(b)
	w.configure("mini on MiniPC")
	w.click("Projects & tools")
	w.shows("Garden")
	b.stop()
	w.click("Assign Garden")
	w.shows("Could not save")
	w.until("the saved state", func() bool { return !w.Checked("Assign Garden") })
}

func TestAssistantListShowsProjectsAndEmptyState(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.settings("Assistants")
	w.shows("No assistants yet")
	w.snapshot("assistants-empty")
	ctx, rt := t.Context(), f.back.runtime(f.back.home)
	id := f.assistant()
	project, err := rt.CreateProject(ctx, "Orchard")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = rt.AddProjectAgent(ctx, project.ID, id); err != nil {
		t.Fatal(err)
	}
	if _, err = rt.CreateAssistant(ctx, "Taylor"); err != nil {
		t.Fatal(err)
	}
	again := f.open()
	again.settings("Assistants")
	again.shows("Configure callo on This Mac")
	again.shows("Orchard")
	again.shows("None")
	again.snapshot("assistants-list")
	again.click("Configure callo on This Mac")
	again.shows("Standing instructions")
	again.click("Open chat")
	again.shows("Message callo")
}
