package runtime_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestSessionMachinesListsExactTargetsAndDisconnectedComputers(t *testing.T) {
	h, _ := newPairedHost(t)
	on := h.connectNative(t, "same name", t.TempDir(), &fakeDriver{})
	off, _ := h.pair(t, "asleep")
	got, err := h.rt.SessionMachines(deadline(t))
	if err != nil {
		t.Fatal(err)
	}
	want := []runtime.SessionMachine{
		{ID: on, Name: "same name", Workspace: remoteWorkspace, Connected: true},
		{ID: off, Name: "asleep"},
	}
	if len(got) != len(want) {
		t.Fatalf("machines = %+v, want %+v", got, want)
	}
	for _, m := range want {
		if !slices.Contains(got, m) {
			t.Errorf("machines = %+v, missing %+v", got, m)
		}
	}
}

func TestSessionMachinesIsEmptyWithoutPairedComputers(t *testing.T) {
	rt := runtime.New(runtime.Options{DataDir: t.TempDir(), Workspace: t.TempDir()})
	got, err := rt.SessionMachines(deadline(t))
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("machines = %#v, %v; want an empty list", got, err)
	}
}

func TestConversationViewReportsSavedMachineAfterReload(t *testing.T) {
	h, data := newPairedHost(t)
	remote := t.TempDir()
	id := h.connectNative(t, "target", remote, nil)
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("write", "computer_shell", `{"command":"printf exact > made.txt"}`))
		}
		return answer("done")
	})
	target := id + "/" + remoteWorkspace
	for _, selector := range []string{target, "local", ""} {
		var seen events
		if _, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "work", Machine: selector, Model: gateway.model()}, seen.observe); err != nil {
			t.Fatal(err)
		}
		fresh := runtime.New(runtime.Options{DataDir: data, Workspace: h.workspace})
		view, err := fresh.ReadConversation(deadline(t), seen.accepted(t).ConversationID)
		if err != nil || view.Machine != selector {
			t.Errorf("selector %q: saved machine = %q, %v", selector, view.Machine, err)
		}
	}
	if _, err := os.Stat(filepath.Join(remote, "made.txt")); err != nil {
		t.Errorf("the command did not run on the selected Computer: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.workspace, "made.txt")); err == nil {
		t.Error("the command ran in the local checkout")
	}
}
