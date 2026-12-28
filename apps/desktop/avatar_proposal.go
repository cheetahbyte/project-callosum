package main

import (
	"context"
	"encoding/json"
	"log"
	"reflect"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func (a *app) messengerReply(c *chat, text func() string, done func() bool) {
	opts := a.chatMD
	if c.assistant != "" {
		opts = messengerMarkdown()
		opts.Code = map[string]func(*markdown.CodeBlockView){"avatar": func(block *markdown.CodeBlockView) {
			ui.DynamicOn(func() string {
				if block.Open() {
					return ""
				}
				return strings.TrimSpace(block.Code())
			}, func(definition string) {
				look, err := runtime.PreviewAvatarJSON(definition)
				if err != nil {
					markdown.DefaultCodeBlock(block)
					return
				}
				a.avatarProposal(c, look, definition)
			})
		}}
	}
	markdown.Stream(text, done, opts)
}

func avatarPreview(look runtime.AvatarItem, previewSize float32) {
	preview := ui.NewAsync(nil, func(_ context.Context, _ struct{}) (*ui.Bitmap, error) {
		renderer, err := newMascot(look, mascotPixels)
		if err == nil {
			defer renderer.close()
			frame, renderErr := renderer.render(false, time.Now())
			if renderErr == nil {
				return ui.NewBitmap(frame), nil
			}
			err = renderErr
		}
		log.Printf("showing a still avatar proposal: %v", err)
		return nil, nil
	})
	ui.Box().Label("Avatar preview").Style(square(previewSize)).Children(func() {
		still := func() { ui.Image(avatarPicture(look)).Fit(ui.Contain).Style(square(previewSize)) }
		ui.Loading(still, func() {
			ui.DynamicOn(preview.Get, func(bitmap *ui.Bitmap) {
				if bitmap == nil {
					still()
					return
				}
				ui.Image(bitmap).Fit(ui.Contain).Style(square(previewSize))
			})
		})
	})
}

func (a *app) avatarProposal(c *chat, look runtime.AvatarItem, definition string) {
	const previewSize = 100
	name := look.Shape
	if look.CustomAvatar != nil {
		name = look.Name
	}
	problem := ui.NewSignal("")
	current := ui.NewMemo(func() bool { return c.avatarProblem.Get() == "" && reflect.DeepEqual(c.look.Get(), look) })
	ui.Column().Style(s.Gap(8), s.Padding(8, 0), s.MinWidth(210)).Children(func() {
		ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
			avatarPreview(look, previewSize)
			ui.Column().Style(s.Gap(3), s.MinWidth(0)).Children(func() {
				ui.Text("Proposed avatar").Style(s.FontSize(12), s.TextColor(colMuted))
				ui.Text(name).Style(s.FontWeight(s.Semibold))
				ui.Text(look.Material+" · "+look.Color).Style(s.FontSize(12), s.TextColor(colMuted))
				ui.Show(current, func() {
					ui.Text("Current avatar").Style(s.FontSize(12), s.TextColor(colMuted))
				}, func() {
					ui.PrimaryButton(func() string {
						if c.applyingAvatar.Get() {
							return "Applying…"
						}
						return "Apply"
					}).Label("Apply avatar: " + name).Disabled(c.applyingAvatar).OnClick(func() {
						a.applyAvatar(c, look, definition, problem)
					})
				})
			})
		})
		ui.Show(func() bool { return problem.Get() != "" }, func() {
			ui.Text(problem).Style(s.FontSize(12), s.TextColor(colRed))
		})
	})
}

func (a *app) applyAvatar(c *chat, look runtime.AvatarItem, definition string, problem *ui.Signal[string]) {
	if c.assistant == "" || a.helpers[c.key] != c || c.applyingAvatar.Peek() {
		return
	}
	l := a.link(c)
	c.applyingAvatar.Set(true)
	problem.Set("")
	go func() {
		err := a.saveAvatar(l, definition)
		a.ui.Post(func() {
			c.applyingAvatar.Set(false)
			if err != nil {
				problem.Set("Could not apply avatar: " + err.Error())
				return
			}
			c.setAvatar(look)
			items := slices.Clone(a.assistants.Peek())
			if i := slices.IndexFunc(items, func(x assistant) bool { return x.key() == c.key }); i >= 0 {
				items[i].Avatar = look
				a.assistants.Set(items)
			}
			a.refreshTray()
			a.refreshChatAvatar(c)
		})
	}()
}

func (a *app) saveAvatar(l link, definition string) error {
	if l.host == "" {
		ctx, cancel := context.WithTimeout(a.ctx, callTimeout)
		defer cancel()
		return a.back.runtime(l.workspace).SetAssistantAvatarJSON(ctx, l.assistant, definition)
	}
	return a.onHost(l, func(ctx context.Context, host *client.Client) error {
		_, err := host.ManageAssistants(ctx, wire.ManageRequest{Action: wire.ManageAvatar, ID: l.assistant, Avatar: json.RawMessage(definition)})
		return err
	})
}
