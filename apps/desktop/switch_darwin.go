package main

import (
	"fmt"
	"sync"

	"github.com/ebitengine/purego/objc"
	_ "github.com/egoist/mygo/native" // puts views of the system in windows
	"github.com/egoist/mygo/ui"
)

const controlSizeSmall = 1

// nativeSwitch is an NSSwitch, which the system draws as Liquid Glass, on a
// ground of the page's color. It is used on the main thread only.
type nativeSwitch struct {
	ground, control objc.ID
	size            ui.Size
}

type cocoaSize struct{ W, H float64 }

type cocoaRect struct{ X, Y, W, H float64 }

var switchChanged = map[objc.ID]func(bool){}

var switchTarget = sync.OnceValues(func() (objc.ID, error) {
	class, err := objc.RegisterClass("CallosumSwitchTarget", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{{
		Cmd: objc.RegisterName("changed:"),
		Fn: func(_ objc.ID, _ objc.SEL, sender objc.ID) {
			if changed := switchChanged[sender]; changed != nil {
				changed(objc.Send[int](sender, objc.RegisterName("state")) == 1)
			}
		},
	}})
	if err != nil {
		return 0, fmt.Errorf("make the switch target: %w", err)
	}
	return objc.ID(class).Send(objc.RegisterName("new")), nil
})

func nsString(text string) objc.ID {
	return objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), text)
}

func newNativeSwitch(label string, on bool, changed func(bool)) (platformSwitch, error) {
	target, err := switchTarget()
	if err != nil {
		return nil, err
	}
	control := objc.ID(objc.GetClass("NSSwitch")).Send(objc.RegisterName("new"))
	control.Send(objc.RegisterName("setControlSize:"), controlSizeSmall)
	control.Send(objc.RegisterName("setTarget:"), target)
	control.Send(objc.RegisterName("setAction:"), objc.RegisterName("changed:"))
	control.Send(objc.RegisterName("setAccessibilityLabel:"), nsString(label))
	fit := objc.Send[cocoaSize](control, objc.RegisterName("intrinsicContentSize"))

	// The glass of the knob grows past the switch while it is dragged.
	const room = 8
	w, h := fit.W+2*room, fit.H+2*room
	ground := objc.ID(objc.GetClass("NSView")).Send(objc.RegisterName("new"))
	ground.Send(objc.RegisterName("setWantsLayer:"), true)
	ground.Send(objc.RegisterName("setFrame:"), cocoaRect{W: w, H: h})
	control.Send(objc.RegisterName("setFrame:"), cocoaRect{X: room, Y: room, W: fit.W, H: fit.H})
	const flexibleMargins = 1 | 4 | 8 | 32
	control.Send(objc.RegisterName("setAutoresizingMask:"), flexibleMargins)
	ground.Send(objc.RegisterName("addSubview:"), control)

	n := &nativeSwitch{ground: ground, control: control, size: ui.Size{Width: float32(w), Height: float32(h)}}
	n.set(on)
	switchChanged[control] = changed
	return n, nil
}

func (n *nativeSwitch) NativeView() uintptr { return uintptr(n.ground) }

func (n *nativeSwitch) bounds() ui.Size { return n.size }

func (n *nativeSwitch) set(on bool) {
	state := 0
	if on {
		state = 1
	}
	if n.control != 0 && objc.Send[int](n.control, objc.RegisterName("state")) != state {
		n.control.Send(objc.RegisterName("setState:"), state)
	}
}

func (n *nativeSwitch) tint(r, g, b uint8) {
	if n.ground == 0 {
		return
	}
	color := objc.ID(objc.GetClass("NSColor")).Send(objc.RegisterName("colorWithSRGBRed:green:blue:alpha:"),
		float64(r)/255, float64(g)/255, float64(b)/255, 1.0)
	n.ground.Send(objc.RegisterName("layer")).Send(objc.RegisterName("setBackgroundColor:"), color.Send(objc.RegisterName("CGColor")))
}

func (n *nativeSwitch) close() {
	if n.ground == 0 {
		return
	}
	delete(switchChanged, n.control)
	n.ground.Send(objc.RegisterName("removeFromSuperview"))
	n.control.Send(objc.RegisterName("release"))
	n.ground.Send(objc.RegisterName("release"))
	n.ground, n.control = 0, 0
}
