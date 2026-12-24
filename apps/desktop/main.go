//go:build !preview

// Command desktop is the native Callosum desktop client.
package main

import (
	"context"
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

	mygo.Theme.SetSource(mygo.ThemeSource(a.prefs.mode.Peek()))
	defer a.close()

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
			Vibrancy:       mygo.VibrancySidebar,
			Content:        ui.View(a.view),
		})
		a.system = system{
			newSwitch:   newNativeSwitch,
			setTheme:    func(mode string) { mygo.Theme.SetSource(mygo.ThemeSource(mode)) },
			focused:     win.IsFocused,
			keepAwake:   func() func() { return mygo.Power.KeepAwake("Callosum follows work", false) },
			openAtLogin: mygo.App.OpenAtLogin, setLoginItem: mygo.App.SetOpenAtLogin,
			reveal: mygo.Shell.ShowItemInFolder,
			openURL: func(url string) {
				if openErr := mygo.Shell.OpenExternal(url); openErr != nil {
					a.settingsProblem.Set("Could not open the page: " + openErr.Error())
				}
			},
			notify: func(title, body string, clicked func()) {
				n := mygo.NewNotification(mygo.NotificationOptions{Title: title, Body: body, Group: title})
				n.OnClick(func() {
					win.Show()
					win.Focus()
					win.Update(clicked)
				})
				go func() {
					if showErr := n.Show(); showErr != nil {
						log.Printf("notification: %v", showErr)
					}
				}()
			},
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
		a.chooseFiles = func(done func([]string)) {
			go func() {
				paths, openErr := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Multiple: true, ButtonLabel: "Attach"})
				win.Update(func() {
					if openErr != nil {
						a.notice.Set(openErr.Error())
						return
					}
					done(paths)
				})
			}()
		}
		win.OnFocus(a.refresh)
	})
	if err = mygo.App.Run(); err != nil {
		log.Print(err)
	}
}
