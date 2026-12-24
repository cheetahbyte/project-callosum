package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"image"
	"time"

	mascot "github.com/orbiq-one/bot-mascot/go"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

type nativeMascot struct{ avatar *mascot.Avatar }

// mascotShape is the name of a built-in shape, or a custom definition.
func mascotShape(look runtime.AvatarItem) (string, error) {
	if look.CustomAvatar == nil {
		return look.Shape, nil
	}
	definition := *look.CustomAvatar
	if definition.Version == 0 {
		definition.Version, definition.ID, definition.Name = 1, "custom", cmp.Or(definition.Name, "Custom")
	}
	data, err := json.Marshal(definition)
	return string(data), err
}

// silhouette is the outline and eyes of a look in the mascot's space.
func silhouette(look runtime.AvatarItem) (outline, eyes string, err error) {
	shape, err := mascotShape(look)
	if err != nil {
		return "", "", err
	}
	drawn, err := mascot.NewSilhouette(cmp.Or(shape, "chat"))
	if err != nil {
		return "", "", err
	}
	for _, eye := range drawn.Eyes {
		eyes += fmt.Sprintf(`<ellipse cx="%g" cy="%g" rx="%g" ry="%g"/>`, eye.X+eye.Width/2, eye.Y+eye.Height/2, eye.Width/2, eye.Height/2)
	}
	return drawn.Outline, eyes, nil
}

// newMascot loads the native renderer. It is an error if its library was not
// built or bundled.
func newMascot(look runtime.AvatarItem, size int) (mascotRenderer, error) {
	shape, err := mascotShape(look)
	if err != nil {
		return nil, err
	}
	opts := mascot.Options{Shape: shape, Material: mascot.Material(look.Material), Color: look.Color, Size: size}
	if custom := look.CustomAvatar; custom != nil && custom.Version != 0 {
		opts.Shape, opts.Definition = "", []byte(shape)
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

func (m nativeMascot) close() { m.avatar.Close() }
