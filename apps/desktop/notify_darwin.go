//go:build darwin && !preview

package main

import (
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

func readNotificationStatus(receive func(bool)) {
	if !mygo.NotificationsSupported() {
		return
	}
	const authorizationDenied = 1
	center := objc.ID(objc.GetClass("UNUserNotificationCenter")).Send(objc.RegisterName("currentNotificationCenter"))
	reply := objc.NewBlock(func(_ objc.Block, settings objc.ID) {
		receive(objc.Send[int](settings, objc.RegisterName("authorizationStatus")) == authorizationDenied)
	})
	defer reply.Release()
	center.Send(objc.RegisterName("getNotificationSettingsWithCompletionHandler:"), uintptr(reply))
}
