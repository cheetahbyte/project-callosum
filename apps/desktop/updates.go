package main

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
)

const startProof = 10 * time.Second

// useUpdates adds the updater, which checks daily, to releases. Copies built on
// this Mac have none, so that a release never replaces them.
func useUpdates() bool {
	if !mygo.Updater.Enabled() {
		return false
	}
	mygo.Use(updater.Plugin)
	mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
		{Role: mygo.RoleAppMenu, Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleAbout},
			updater.MenuItem(),
			mygo.Separator(),
			{Role: mygo.RoleServices},
			mygo.Separator(),
			{Role: mygo.RoleHide},
			{Role: mygo.RoleHideOthers},
			{Role: mygo.RoleUnhide},
			mygo.Separator(),
			{Role: mygo.RoleQuit},
		}},
		{Role: mygo.RoleFileMenu},
		{Role: mygo.RoleEditMenu},
		{Role: mygo.RoleViewMenu},
		{Role: mygo.RoleWindowMenu},
	}))
	return true
}

func (a *app) offerUpdates(hidden bool) {
	a.system.version = mygo.App.Version()
	a.system.updates = &updates{check: updater.CheckForUpdates, automatic: updater.AutomaticChecks, setAutomatic: updater.SetAutomaticChecks}
	if version := mygo.Updater.RolledBack(); version != "" {
		a.notice.Set("Version " + version + " did not start, so Callosum went back to " + a.system.version + ".")
	}
	if hidden {
		// A window that shows proves that an update works. Without one, staying
		// up has to, or the next launch goes back to the previous version.
		time.AfterFunc(startProof, mygo.Updater.ConfirmStart)
	}
}
