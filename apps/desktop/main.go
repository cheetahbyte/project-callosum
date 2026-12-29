//go:build !preview

// Command desktop is the native Callosum desktop client.
package main

import (
	"context"
	"errors"
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// keychain keeps the credentials where the SwiftUI app does, so that both use
// the same pairings.
type keychain struct{ mygo.SecretsModule }

func (k keychain) Set(address string, secret []byte) error {
	return k.SecretsModule.Set(address, secret)
}

func main() {
	back := newBackend()
	path, err := configPath()
	if err != nil {
		log.Fatal(err)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := newApp(ctx, back, cfg)
	a.credentials = keychain{mygo.Secrets.Service("CallosumDesktop.personal-host")}

	hidden := a.startsHidden()
	if hidden {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	}
	mygo.Theme.SetSource(mygo.ThemeSource(a.prefs.mode.Peek()))
	defer a.close()

	var main *mygo.Window
	mygo.App.OnNotificationClick(func(id string) {
		if main == nil {
			a.openNotified(id)
			return
		}
		main.Update(func() { a.openNotified(id) })
	})

	canUpdate := useUpdates()
	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:          "Callosum",
			Width:          1320,
			Height:         860,
			MinWidth:       820,
			MinHeight:      520,
			TitleBarStyle:  mygo.TitleBarHiddenInset,
			TitleBarHeight: topBarHeight,
			StateKey:       "main",
			Hidden:         hidden,
			Vibrancy:       mygo.VibrancySidebar,
			Content:        ui.View(a.view),
		})
		main = win
		item := &trayItem{app: a, win: win, color: ui.NewSignal(float32(1))}
		a.system = system{
			notificationStatus: readNotificationStatus,
			raise:              item.raise, tray: item.show,
			newSwitch:   newNativeSwitch,
			setTheme:    func(mode string) { mygo.Theme.SetSource(mygo.ThemeSource(mode)) },
			focused:     win.IsFocused,
			keepAwake:   func() func() { return mygo.Power.KeepAwake("Callosum follows work", false) },
			openAtLogin: mygo.App.OpenAtLogin, setLoginItem: mygo.App.SetOpenAtLogin,
			reveal: mygo.Shell.ShowItemInFolder, preview: previewSentFile, save: item.saveFile,
			openURL: func(url string) {
				if openErr := mygo.Shell.OpenExternal(url); openErr != nil {
					a.settingsProblem.Set("Could not open the page: " + openErr.Error())
				}
			},
			notify: func(n notification, blocked func(bool)) {
				shown := mygo.NewNotification(mygo.NotificationOptions{ID: n.id, Title: n.title, Body: n.body, Group: n.id})
				go func() {
					showErr := shown.Show()
					denied := errors.Is(showErr, mygo.ErrNotificationsDenied)
					if showErr != nil && !denied {
						log.Printf("notification: %v", showErr)
						return
					}
					win.Update(func() { blocked(denied) })
				}()
			},
		}
		if canUpdate {
			a.offerUpdates(hidden)
		}
		a.chooseFolder = func(done func(string)) {
			go func() {
				paths, openErr := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Directory: true, ButtonLabel: "Add Project"})
				win.Update(func() {
					switch {
					case openErr != nil:
						a.notice.Set(openErr.Error())
					case len(paths) > 0:
						done(paths[0])
					}
				})
			}()
		}
		a.bindDefinitionPicker(win)
		a.chooseFiles = item.chooseFiles
		win.OnFocus(a.focused)
		win.OnClose(item.closeWindow)
		mygo.App.OnActivate(func(bool) {
			if !win.IsVisible() {
				item.raise()
			}
		})
		a.refreshTray()
	})
	if err = mygo.App.Run(); err != nil {
		log.Print(err)
	}
}
