package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

var (
	sentFileIcon       = newIcon(`<path d="M8 3H13.38A1.5 1.5 0 0 1 14.44 3.44L18.56 7.56A1.5 1.5 0 0 1 19 8.62V18A3 3 0 0 1 16 21H8A3 3 0 0 1 5 18V6A3 3 0 0 1 8 3Z"/><path d="M14 3V6a2 2 0 0 0 2 2H19"/>`)
	sentImageIcon      = newIcon(`<rect x="3" y="4" width="18" height="16" rx="3"/><circle cx="8" cy="10" r="2"/><path d="M7 20L13.73 13.27A2 2 0 0 1 16.4 13.12L21 16.8"/>`)
	sentVideoIcon      = newIcon(`<rect x="3" y="6" width="12" height="12" rx="3"/><path d="M15 10L18.83 8.09A1.5 1.5 0 0 1 21 9.43V14.57A1.5 1.5 0 0 1 18.83 15.91L15 14"/><path d="M7 10h0"/>`)
	errSentUnavailable = errors.New("the saved copy isn’t available")
)

type sentFile struct {
	item  runtime.AttachmentItem
	index int
	saved bool
}

func savedFiles(items []runtime.AttachmentItem) []sentFile {
	files := make([]sentFile, len(items))
	for i, item := range items {
		files[i] = sentFile{item: item, index: i, saved: true}
	}
	return files
}

func (t *turn) attachmentTiles() []sentFile {
	if items := t.sentFiles.Get(); len(items) > 0 {
		return savedFiles(items)
	}
	files := make([]sentFile, len(t.files))
	for i, name := range t.files {
		files[i] = sentFile{item: runtime.AttachmentItem{Name: name, MIME: mime.TypeByExtension(filepath.Ext(name))}, index: i}
	}
	return files
}

func sentFileKind(mimeType string) (*icon, string) {
	switch {
	case strings.HasPrefix(mimeType, "image/"):
		return sentImageIcon, "Image"
	case strings.HasPrefix(mimeType, "video/"):
		return sentVideoIcon, "Video"
	default:
		return sentFileIcon, "File"
	}
}

func sentFileDetail(kind string, size int64) string {
	switch {
	case size <= 0:
		return kind
	case size < 1024:
		return fmt.Sprintf("%s · %d B", kind, size)
	case size < 1<<20:
		return fmt.Sprintf("%s · %.1f KiB", kind, float64(size)/1024)
	default:
		return fmt.Sprintf("%s · %.1f MiB", kind, float64(size)/(1<<20))
	}
}

func (a *app) sentAttachments(c *chat, t *turn) {
	ui.Show(func() bool { return len(t.files) > 0 || len(t.sentFiles.Get()) > 0 }, func() {
		a.sentAttachmentTiles(c, t, previewSentFile)
	})
}

func (a *app) sentAttachmentTiles(c *chat, t *turn, preview func(string, []byte) error) {
	ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Justify(s.End), s.Gap(6)).Children(func() {
		ui.For(t.attachmentTiles, func(f sentFile) int { return f.index }, func(f sentFile) {
			a.sentAttachmentTile(c, t, f, preview)
		})
	})
}

func (a *app) sentAttachmentTile(c *chat, t *turn, f sentFile, preview func(string, []byte) error) {
	unsupported := c.host != "" && c.assistant == ""
	name := attachment.CleanName(f.item.Name)
	glyph, kind := sentFileKind(f.item.MIME)
	busy, failure := ui.NewSignal(false), ui.NewSignal(false)
	ready := func() bool { return !unsupported && (f.saved || t.done.Get()) }
	fileTile(tile{
		label: "Preview " + name, name: name, glyph: glyph, busy: busy.Get, ready: ready,
		tip: func() string {
			switch {
			case unsupported:
				return "Saved copies aren’t available for chats on a paired host"
			case !ready():
				return "Preview available when this turn ends"
			default:
				return name
			}
		},
		detail: func() string {
			switch {
			case failure.Get():
				return "Can’t preview · Click to retry"
			case unsupported:
				return kind + " · No preview on this Mac"
			case !ready():
				return kind + " · Awaiting saved copy"
			default:
				return sentFileDetail(kind, f.item.Size)
			}
		},
		click: a.previewAttachmentClick(c, t, f, ready, busy, failure, preview),
	})
}

type tile struct {
	label, name string
	glyph       *icon
	busy, ready func() bool
	tip, detail func() string
	click       func()
}

func fileTile(x tile) {
	ui.ButtonBase().Label(x.label).Tooltip(x.tip).Disabled(func() bool { return !x.ready() || x.busy() }).Style(
		s.MaxWidth(s.Percent(100)), s.MinWidth(0), s.Gap(8), s.Padding(7, 10), s.Radius(10),
		s.Background(colBubble), s.BorderWidth(1), s.BorderColor(colOutline),
		s.When(x.ready, s.Cursor(s.CursorPointer), s.Hover(s.Background(colSelected)), s.Focused(s.BorderColor(colLink))),
	).OnClick(x.click).Children(func() {
		ui.Box().Style(square(30), s.NoShrink(true), s.Radius(7), s.Background(colOutline), s.Align(s.Center), s.Justify(s.Center), s.TextColor(colSecondary)).Children(func() {
			ui.Show(x.busy, func() { ui.Spinner().Style(square(15)) }, func() { ui.Icon(x.glyph.get()).Style(square(18)) })
		})
		ui.Column().Style(s.Gap(2), s.MinWidth(0), s.MaxWidth(240)).Children(func() {
			ui.Text(x.name).Style(s.SingleLine(true), s.MinWidth(0), s.FontSize(13), s.FontWeight(s.Medium))
			ui.Text(x.detail).Style(s.SingleLine(true), s.MinWidth(0), s.FontSize(11), s.TextColor(colMuted))
		})
	})
}

func (a *app) previewAttachmentClick(c *chat, t *turn, f sentFile, ready func() bool, busy, failure *ui.Signal[bool], preview func(string, []byte) error) func() {
	run := a.worker()
	return func() {
		if !ready() || busy.Peek() {
			return
		}
		busy.Set(true)
		failure.Set(false)
		l, runID := a.link(c), t.runID
		run(func(ctx context.Context) (func() error, error) {
			ctx, cancel := context.WithTimeout(ctx, callTimeout)
			defer cancel()
			item, data, err := a.readSentFile(ctx, l, runID, f)
			return func() error { return preview(item.Name, data) }, err
		}, func(err error) {
			busy.Set(false)
			failure.Set(err != nil)
		})
	}
}

func (a *app) readSentFile(ctx context.Context, l link, runID string, file sentFile) (runtime.AttachmentItem, []byte, error) {
	if runID == "" || file.index < 0 || (l.host != "" && (l.workRun != "" || l.assistant == "")) {
		return runtime.AttachmentItem{}, nil, errSentUnavailable
	}
	if !file.saved {
		var view runtime.ConversationView
		var err error
		switch {
		case l.host != "" && l.remote == nil:
			return runtime.AttachmentItem{}, nil, errNotConnected
		case l.host != "":
			view, err = l.remote.AssistantChat(ctx, l.assistant)
		case l.assistant != "":
			view, err = a.back.runtime(l.workspace).ReadAssistantChat(ctx, l.assistant)
		default:
			view, err = a.back.runtime(l.workspace).ReadConversation(ctx, l.conversation)
		}
		if err != nil {
			return runtime.AttachmentItem{}, nil, err
		}
		for _, turn := range view.Turns {
			if turn.RunID == runID && file.index < len(turn.Attachments) {
				file.item = turn.Attachments[file.index]
				file.saved = true
				break
			}
		}
	}
	if !file.saved || file.item.Size <= 0 || file.item.Size > attachment.MaxBytes {
		return runtime.AttachmentItem{}, nil, errSentUnavailable
	}
	var data []byte
	var err error
	switch {
	case l.host != "" && l.remote == nil:
		return runtime.AttachmentItem{}, nil, errNotConnected
	case l.host != "":
		data, err = l.remote.AssistantAttachment(ctx, l.assistant, runID, file.index)
	case l.assistant != "":
		data, err = a.back.runtime(l.workspace).ReadAssistantChatAttachment(ctx, l.assistant, runID, file.index)
	default:
		data, err = readLocalSentFile(a.back.dataDir, file.item)
	}
	if err != nil {
		return runtime.AttachmentItem{}, nil, err
	}
	if int64(len(data)) != file.item.Size {
		return runtime.AttachmentItem{}, nil, errSentUnavailable
	}
	return file.item, data, nil
}

func readLocalSentFile(dataDir string, item runtime.AttachmentItem) ([]byte, error) {
	// Project transcripts expose a local stored path, not a byte endpoint.
	// Recover the content address, then let ReadSaved confine and verify it.
	hash := filepath.Base(filepath.Dir(item.Path))
	sum, err := hex.DecodeString(hash)
	file := attachment.File{SHA256: hash, Name: item.Name, Size: item.Size}
	if err != nil || len(sum) != 32 || !filepath.IsAbs(dataDir) ||
		attachment.CleanName(item.Name) != item.Name || file.Path(dataDir) != item.Path {
		return nil, errSentUnavailable
	}
	return attachment.ReadSaved(dataDir, file)
}

func stageSentFile(parent, name string, data []byte) (path string, remove func(), err error) {
	dir, err := os.MkdirTemp(parent, "callosum-preview-*")
	if err != nil {
		return "", nil, err
	}
	remove = func() { _ = os.RemoveAll(dir) }
	// Keep the extension for Quick Look, but never let a transcript name a path.
	name = attachment.CleanName(strings.ReplaceAll(name, ":", "_"))
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		name = "file"
	}
	path = filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		remove()
		return "", nil, err
	}
	return path, remove, nil
}

func previewSentFile(name string, data []byte) error {
	path, remove, err := stageSentFile("", name, data)
	if err != nil {
		return err
	}
	// Preview only. Opening with an associated app could launch an executable.
	if err := mygo.Shell.PreviewItem(path); err != nil {
		remove()
		return err
	}
	mygo.App.OnQuit(remove)
	return nil
}

func saveCopy(parent *mygo.Window, name string, data []byte) error {
	path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: parent, DefaultPath: name, CreateDirectories: true})
	if err != nil || path == "" {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
