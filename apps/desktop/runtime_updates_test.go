package main

import (
	"strings"
	"testing"

	callosum "github.com/cheetahbyte/project-callosum"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

func TestRemoteRuntimeUpdateStatus(t *testing.T) {
	for _, tc := range []struct {
		version string
		pending bool
		want    string
	}{
		{"0.2.9", false, "Update available"},
		{"0.2.10", false, "Runtime 0.2.10"},
		{"0.2.11", false, "Runtime 0.2.11"},
		{"0.2.10-rc.1", false, "Update available"},
		{"", false, "Version unavailable"},
		{"unknown", false, "Version unavailable"},
		{"0.2.10", true, "Restart needed"},
	} {
		got := remoteRuntimeStatus(tc.version, "0.2.10", tc.pending)
		if !strings.HasPrefix(got, tc.want) {
			t.Errorf("%q => %q, want %q", tc.version, got, tc.want)
		}
	}
}

func TestRuntimeUpdatesInConnections(t *testing.T) {
	f := newFixture(t)
	b := f.box()
	w := f.paired(b)
	h := w.app.host(b.addr)
	w.until("runtime versions", func() bool {
		return h.site.info.Peek().version == callosum.Version() && len(w.app.site.info.Peek().locals) > 0 && !w.app.site.reading && !h.site.reading
	})
	if w.HasText("Update pending") {
		t.Fatal("up-to-date runtime is pending")
	}
	local := w.app.site.info.Peek()
	local.locals = []wire.HostInfo{{Workspace: f.project, Version: "0.1.0", UpdatePending: true}}
	w.app.site.info.Set(local)
	w.shows("Update pending")
	w.click("Update pending")
	w.shows("Local runtimes")
	w.until("refreshed hosts", func() bool { return !w.app.site.reading && !h.site.reading })
	w.app.site.info.Set(local)
	paired := h.site.info.Peek()
	paired.version = "0.1.0"
	h.site.info.Set(paired)
	w.shows("Update available")
	w.shows("Restarts automatically")
	w.snapshot("runtime-updates")
	h.state.Set(hostOffline)
	w.Frame()
	if w.HasText("Update available") {
		t.Fatal("offline host kept a stale warning")
	}
	w.click("Back to app")
	w.app.refreshSites()
	w.until("pending cleared", func() bool { return !w.app.site.reading && !w.HasText("Update pending") })
}
