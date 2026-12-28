package main

import (
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/mod/semver"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

func remoteRuntimeStatus(version, release string, pending bool) string {
	if pending {
		return "Restart needed · A replacement is installed on this host."
	}
	v := "v" + strings.TrimPrefix(version, "v")
	target := "v" + strings.TrimPrefix(release, "v")
	if !semver.IsValid(v) {
		return "Version unavailable · Check for updates on this host."
	}
	if semver.IsValid(target) && semver.Compare(v, target) < 0 {
		return "Update available · Runtime " + version + " · This Mac uses " + release
	}
	return "Runtime " + version
}

func (a *app) runtimeUpdateIndicator() {
	ui.Show(func() bool {
		return slices.ContainsFunc(a.site.info.Get().locals, func(h wire.HostInfo) bool { return h.UpdatePending })
	}, func() {
		ui.Row().Label("Update pending").Role(ui.RoleButton).Tooltip("View runtime updates in Connections").Style(styleRow).OnClick(func() { a.openSettings("hosts") }).Children(func() {
			iconView(iconRefresh, colSecondary).Style(square(15))
			ui.Text("Update pending").Style(styleRowText, s.TextColor(colSecondary))
		})
	})
}

func (a *app) localRuntimeSettings() {
	hosts := ui.NewMemoFunc(func() []wire.HostInfo { return a.site.info.Get().locals }, slices.Equal)
	ui.Show(func() bool { return len(hosts.Get()) > 0 }, func() {
		settingGroup("Local runtimes", func() {
			ui.For(hosts, func(h wire.HostInfo) wire.HostInfo { return h }, func(h wire.HostInfo) {
				title := filepath.Base(h.Workspace)
				if h.Workspace == a.back.home {
					title = "Assistant runtime"
				}
				status := "Runtime " + h.Version
				switch {
				case h.UpdatePending && h.ManualRestart:
					status = "Restart needed · Restart this network host after work finishes."
				case h.UpdatePending:
					status = "Update pending · Restarts automatically when work finishes."
				case h.Version == "":
					status = "Version unavailable · Restart this older host once after updating."
				}
				settingRow(title, status+"\n"+h.Workspace, nil)
			})
		})
	})
}
