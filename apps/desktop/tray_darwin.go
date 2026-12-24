package main

import (
	"log"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

type affine struct{ A, B, C, D, X, Y float64 }

// windowServer scales windows as they are, with their glass and shadow, which
// AppKit has no call for. Without it the panel only fades.
var windowServer = sync.OnceValue(func() func(window int32, to affine) {
	lib, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY)
	if err != nil {
		log.Printf("the menu bar panel only fades: %v", err)
		return nil
	}
	connection, err := purego.Dlsym(lib, "CGSMainConnectionID")
	if err != nil {
		log.Printf("the menu bar panel only fades: %v", err)
		return nil
	}
	transform, err := purego.Dlsym(lib, "CGSSetWindowTransform")
	if err != nil {
		log.Printf("the menu bar panel only fades: %v", err)
		return nil
	}
	var connect func() int32
	var set func(connection, window int32, to affine) int32
	purego.RegisterFunc(&connect, connection)
	purego.RegisterFunc(&set, transform)
	return func(window int32, to affine) { set(connect(), window, to) }
})

// placeWindow shows a window with its top left corner at a point of the screen
// and scaled, without changing its frame.
func placeWindow(handle uintptr, x, y, scale float64) {
	place := windowServer()
	if place == nil || handle == 0 {
		return
	}
	number := objc.Send[int](objc.ID(handle), objc.RegisterName("windowNumber"))
	if number > 0 {
		place(int32(number), affine{A: 1 / scale, D: 1 / scale, X: -x / scale, Y: -y / scale}) //nolint:gosec // Window numbers are 32 bits in the window server.
	}
}

// floatOverMenuBar puts a window above the menu bar and the panel on each space.
func floatOverMenuBar(handle uintptr) {
	const level, everySpace, transient, overFullScreen = 102, 1 << 0, 1 << 3, 1 << 8
	window := objc.ID(handle)
	window.Send(objc.RegisterName("setLevel:"), level)
	window.Send(objc.RegisterName("setCollectionBehavior:"), everySpace|transient|overFullScreen)
}

// markTray puts the pill of an open item behind the icon. MyGo gives no access
// to the item's button, and AppKit's own highlight ends with the click. Without
// a button nothing is marked.
func markTray(open bool) {
	send := func(id objc.ID, name string) objc.ID { return id.Send(objc.RegisterName(name)) }
	windows := send(send(objc.ID(objc.GetClass("NSApplication")), "sharedApplication"), "windows")
	kind := objc.GetClass("NSStatusBarButton")
	var find func(view objc.ID) objc.ID
	find = func(view objc.ID) objc.ID {
		if view == 0 || objc.Send[bool](view, objc.RegisterName("isKindOfClass:"), kind) {
			return view
		}
		views := send(view, "subviews")
		for i := range objc.Send[uint](views, objc.RegisterName("count")) {
			if found := find(views.Send(objc.RegisterName("objectAtIndex:"), i)); found != 0 {
				return found
			}
		}
		return 0
	}
	for i := range objc.Send[uint](windows, objc.RegisterName("count")) {
		window := windows.Send(objc.RegisterName("objectAtIndex:"), i)
		if !objc.Send[bool](window, objc.RegisterName("isKindOfClass:"), objc.GetClass("NSStatusBarWindow")) {
			continue
		}
		button := find(send(window, "contentView"))
		if button == 0 {
			continue
		}
		button.Send(objc.RegisterName("setWantsLayer:"), true)
		layer := send(button, "layer")
		layer.Send(objc.RegisterName("setCornerRadius:"), objc.Send[cocoaRect](button, objc.RegisterName("bounds")).H/2)
		fill := objc.ID(0)
		if open {
			fill = send(objc.ID(objc.GetClass("NSColor")).Send(objc.RegisterName("colorWithWhite:alpha:"), 1.0, 0.2), "CGColor")
		}
		layer.Send(objc.RegisterName("setBackgroundColor:"), fill)
	}
}
