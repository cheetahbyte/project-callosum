package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/tui"
)

func scopedUI(t *testing.T, enabled ...string) (*attachUI, *callosumHost) {
	t.Helper()
	h, s := startCallosumSession(t)
	h.models = []client.Model{{Upstream: "demo", ID: "a"}, {Upstream: "demo", ID: "b"}, {Upstream: "demo", ID: "c"}}
	s.settingsHome = t.TempDir()
	if err := config.SetEnabledModels(s.settingsHome, enabled); err != nil {
		t.Fatal(err)
	}
	a := hostedShortcutUI()
	a.screen.EndStart()
	a.client = s
	a.state.Model = "demo/a"
	a.loadModelCatalog(false)
	applyRPC(t, a)
	return a, h
}

func applyRPC(t *testing.T, a *attachUI) {
	t.Helper()
	r := nextRPCResult(t, a)
	if r.err != nil {
		t.Fatal(r.err)
	}
	r.fn()
}

func savedScope(t *testing.T, a *attachUI) []string {
	t.Helper()
	refs, err := config.EnabledModels(a.client.(*callosumSession).settingsHome)
	if err != nil {
		t.Fatal(err)
	}
	return refs
}

func pickerModels(a *attachUI) []string {
	a.submit("/model", modeSend)
	var refs []string
	for {
		item, ok := a.picker.Selected()
		if !ok || len(refs) > 0 && refs[len(refs)-1] == item.Value {
			a.key(tui.Key{Name: "esc"})
			return refs
		}
		refs = append(refs, item.Value)
		a.picker.Move(1)
	}
}

func TestScopedSelectionLimitsPickerAndCyclingForTheNextTurn(t *testing.T) {
	a, h := scopedUI(t)
	if got := pickerModels(a); len(got) != 3 {
		t.Fatalf("/model without a scope offers %v", got)
	}
	a.submit("/scoped", modeSend)
	a.key(tui.Key{Rune: ' '})
	a.key(tui.Key{Name: "down"})
	a.key(tui.Key{Name: "down"})
	a.key(tui.Key{Rune: ' '})
	a.key(tui.Key{Name: "enter"})
	applyRPC(t, a)
	want := []string{"demo/a", "demo/c"}
	if got := savedScope(t, a); !slices.Equal(got, want) {
		t.Fatalf("saved scope = %v, want %v", got, want)
	}
	if got := pickerModels(a); !slices.Equal(got, want) {
		t.Fatalf("/model offers %v, want %v", got, want)
	}
	for _, want := range []string{"demo/c", "demo/a", "demo/c"} {
		a.key(tui.Key{Name: "ctrl+p"})
		applyRPC(t, a)
		if a.state.Model != want {
			t.Fatalf("Ctrl+P switched to %s, want %s", a.state.Model, want)
		}
	}
	if err := a.client.Prompt(t.Context(), "hello", nil); err != nil {
		t.Fatal(err)
	}
	if req := callosumReceive(t, h.starts, "start"); req.Upstream != "demo" || req.Model != "c" {
		t.Fatalf("the turn used %s/%s", req.Upstream, req.Model)
	}
}

func TestScopedKeepsSavedOrderAndUnavailableModels(t *testing.T) {
	a, _ := scopedUI(t, "demo/c", "gone/m", "demo/a")
	a.submit("/scoped", modeSend)
	a.key(tui.Key{Name: "down"})
	a.key(tui.Key{Rune: ' '})
	a.key(tui.Key{Name: "enter"})
	applyRPC(t, a)
	if got, want := savedScope(t, a), []string{"demo/c", "gone/m", "demo/a", "demo/b"}; !slices.Equal(got, want) {
		t.Fatalf("saved scope = %v, want %v", got, want)
	}
	for _, want := range []string{"demo/b", "demo/c", "demo/a"} {
		a.key(tui.Key{Name: "ctrl+p"})
		applyRPC(t, a)
		if a.state.Model != want {
			t.Fatalf("Ctrl+P switched to %s, want %s", a.state.Model, want)
		}
	}
}

func TestScopedEscapeChangesNothing(t *testing.T) {
	a, _ := scopedUI(t, "demo/b", "demo/c")
	a.submit("/scoped", modeSend)
	a.key(tui.Key{Rune: ' '})
	a.key(tui.Key{Name: "esc"})
	want := []string{"demo/b", "demo/c"}
	if got := savedScope(t, a); a.picker != nil || a.modelCatalogBusy || !slices.Equal(got, want) {
		t.Fatalf("after Esc: picker %v, busy %v, saved scope %v", a.picker, a.modelCatalogBusy, got)
	}
	if got := pickerModels(a); !slices.Equal(got, want) {
		t.Fatalf("/model offers %v, want %v", got, want)
	}
}

func TestScopedClearOffersEveryModelAgain(t *testing.T) {
	a, _ := scopedUI(t, "demo/a")
	a.submit("/scoped", modeSend)
	a.key(tui.Key{Rune: ' '})
	a.key(tui.Key{Name: "enter"})
	applyRPC(t, a)
	if got := savedScope(t, a); len(got) != 0 {
		t.Fatalf("saved scope = %v", got)
	}
	if got := pickerModels(a); len(got) != 3 {
		t.Fatalf("/model offers %v", got)
	}
}

func TestScopedSaveFailureKeepsThePreviousScope(t *testing.T) {
	a, _ := scopedUI(t, "demo/b", "demo/c")
	path := filepath.Join(a.client.(*callosumSession).settingsHome, "settings.json")
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.submit("/scoped", modeSend)
	a.key(tui.Key{Rune: ' '})
	a.key(tui.Key{Name: "enter"})
	before := a.screen.NextSeq()
	applyRPC(t, a)
	if a.screen.NextSeq() == before {
		t.Error("the failure was not shown")
	}
	if got := pickerModels(a); !slices.Equal(got, []string{"demo/b", "demo/c"}) {
		t.Errorf("/model offers %v", got)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "{broken" {
		t.Errorf("settings = %q, err %v", data, err)
	}
}

func TestModelCyclingNeedsTwoAvailableScopedModels(t *testing.T) {
	for _, scope := range [][]string{nil, {"demo/b"}, {"demo/b", "gone/m"}} {
		a, _ := scopedUI(t, scope...)
		before := a.screen.NextSeq()
		a.key(tui.Key{Name: "ctrl+p"})
		if a.modelChanging || a.state.Model != "demo/a" || a.screen.NextSeq() == before {
			t.Errorf("scope %v: changing %v, model %s", scope, a.modelChanging, a.state.Model)
		}
	}
}

func TestUnavailableScopeStillOffersModels(t *testing.T) {
	a, _ := scopedUI(t, "gone/m")
	if got := pickerModels(a); len(got) != 3 {
		t.Fatalf("/model offers %v", got)
	}
}
