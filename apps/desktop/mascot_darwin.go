package main

import (
	"cmp"
	"encoding/json"
	"image"
	"time"

	mascot "github.com/orbiq-one/bot-mascot/go"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

type nativeMascot struct{ avatar *mascot.Avatar }

// newMascot loads the native renderer. It is an error if its library was not
// built or bundled.
func newMascot(look runtime.AvatarItem, size int) (mascotRenderer, error) {
	opts := mascot.Options{Shape: look.Shape, Material: mascot.Material(look.Material), Color: look.Color, Size: size}
	if custom := look.CustomAvatar; custom != nil {
		definition := *custom
		if definition.Version == 0 {
			definition.Version, definition.ID, definition.Name = 1, "custom", cmp.Or(definition.Name, "Custom")
		}
		data, err := json.Marshal(definition)
		if err != nil {
			return nil, err
		}
		if custom.Version == 0 {
			opts.Shape = string(data)
		} else {
			opts.Shape, opts.Definition = "", data
		}
	}
	avatar, err := mascot.New(opts)
	if err != nil {
		return nil, err
	}
	return nativeMascot{avatar}, nil
}

func (m nativeMascot) render(working bool, now time.Time) (*image.RGBA, error) {
	state := mascot.Idle
	if working {
		state = mascot.Working
	}
	m.avatar.SetState(state)
	return m.avatar.Render(now)
}
