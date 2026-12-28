package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	replyFileTimeout = 2 * time.Minute
	replyImageSide   = 1600
	enlargedSide     = 4096
	replyImageHeight = 420
	maxPreviewPixels = 40_000_000
	copiedFor        = 1500 * time.Millisecond
	viewerMargin     = 40
	viewerBar        = 48
	attachTool       = "attach_file"
)

var (
	iconSave         = newIcon(`<path d="M12 4V15"/><path d="M7 10L12 15L17 10"/><path d="M4 17V18a3 3 0 0 0 3 3h10a3 3 0 0 0 3-3V17"/>`)
	errImageTooLarge = errors.New("the image has too many pixels to show")
	decoding         = make(chan struct{}, 1)
)

// picture is a decoded image, maybe scaled down, with its natural size.
type picture struct {
	bitmap        *ui.Bitmap
	width, height float32
}

type enlargedImage struct {
	chat *chat
	turn *turn
	file sentFile
}

func previewable(item runtime.AttachmentItem) bool {
	return item.MIME == "image/png" || item.MIME == "image/jpeg" || item.MIME == "image/gif"
}

// checkImage reads only the header, so that a small file cannot claim a huge
// amount of memory.
func checkImage(data []byte) (format string, longest int, err error) {
	size, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", 0, err
	}
	if int64(size.Width)*int64(size.Height) > maxPreviewPixels {
		return "", 0, errImageTooLarge
	}
	return format, max(size.Width, size.Height), nil
}

func decodePreview(data []byte, side int) (*picture, error) {
	_, longest, err := checkImage(data)
	if err != nil {
		return nil, err
	}
	bitmap, err := ui.DecodeBitmapScaled(data, side)
	if err != nil {
		return nil, err
	}
	w, h := ui.ImageSize(bitmap)
	scale := float32(longest) / max(w, h, 1)
	return &picture{bitmap: bitmap, width: w * scale, height: h * scale}, nil
}

func asPNG(data []byte) ([]byte, error) {
	format, _, err := checkImage(data)
	if err != nil || format == "png" {
		return data, err
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	err = png.Encode(&out, decoded)
	return out.Bytes(), err
}

// oneAtATime bounds the memory that decoding the images of a chat takes.
func oneAtATime[T any](ctx context.Context, decode func() (T, error)) (T, error) {
	select {
	case decoding <- struct{}{}:
		defer func() { <-decoding }()
		return decode()
	case <-ctx.Done():
		var none T
		return none, ctx.Err()
	}
}

func (a *app) readReplyFile(ctx context.Context, l link, conversation, runID string, f sentFile) ([]byte, error) {
	if conversation == "" || runID == "" || f.item.Size <= 0 || f.item.Size > attachment.MaxBytes {
		return nil, errSentUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, replyFileTimeout)
	defer cancel()
	var data []byte
	var err error
	switch {
	case l.host == "":
		data, err = a.back.runtime(l.workspace).ReadReplyFile(ctx, conversation, runID, f.index)
	case l.remote == nil:
		return nil, errNotConnected
	default:
		data, err = l.remote.ReplyFile(ctx, conversation, runID, f.index)
	}
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != f.item.Size {
		return nil, errSentUnavailable
	}
	return data, nil
}

// replyReader captures on the window's thread what a read elsewhere needs.
func (a *app) replyReader(c *chat, t *turn, f sentFile) func(context.Context) ([]byte, error) {
	l, conversation, runID := a.link(c), c.id.Peek(), t.runID
	return func(ctx context.Context) ([]byte, error) { return a.readReplyFile(ctx, l, conversation, runID, f) }
}

// worker returns a function that runs work off the window's thread, then
// applies its result there. Both end with the element that asked.
func (a *app) worker() func(work func(context.Context) (apply func() error, err error), done func(error)) {
	window := ui.Current()
	var stops []context.CancelFunc
	ui.OnCleanup(func() {
		for _, stop := range stops {
			stop()
		}
	})
	return func(work func(context.Context) (func() error, error), done func(error)) {
		ctx, stop := context.WithCancel(a.ctx)
		stops = append(stops, stop)
		go func() {
			apply, err := work(ctx)
			window.Post(func() {
				if ctx.Err() != nil {
					return
				}
				if err == nil {
					err = apply()
				}
				done(err)
			})
		}()
	}
}

// takeOutputs lists the files of a turn that just ended. The stream says only
// that a file was attached.
func (a *app) takeOutputs(c *chat, t *turn) {
	t.unlisted.Set(false)
	l := a.link(c)
	go func() {
		view, err := a.read(l)
		if a.ctx.Err() != nil {
			return
		}
		a.ui.Post(func() {
			at := slices.IndexFunc(view.Turns, func(item runtime.TurnItem) bool { return item.RunID == t.runID })
			if err != nil || at < 0 {
				t.unlisted.Set(true)
				return
			}
			t.outputs.Set(slices.Clone(view.Turns[at].Outputs))
		})
	}()
}

func (t *turn) mayHaveOutputs() bool {
	return t.resumed || slices.ContainsFunc(t.steps.Peek(), func(x step) bool { return x.tool == attachTool })
}

func (a *app) replyFiles(c *chat, t *turn, on surface) {
	ui.Show(func() bool { return t.unlisted.Get() }, func() {
		ui.Text("The files of this reply didn’t load. Click to retry.").Role(ui.RoleButton).
			Style(s.FontSize(13), s.TextColor(colMuted), s.Cursor(s.CursorPointer), s.Hover(s.TextColor(colText))).OnClick(func() { a.takeOutputs(c, t) })
	})
	ui.Show(func() bool { return len(t.outputs.Get()) > 0 }, func() {
		ui.Column().Label("Files of this reply").Style(s.Width(s.Fill), s.Gap(12), s.When(func() bool { return c.assistant != "" }, s.MaxWidth(replyWidth), s.Padding(4, 0))).Children(func() {
			ui.For(func() []sentFile { return savedFiles(t.outputs.Get()) }, func(f sentFile) int { return f.index }, func(f sentFile) {
				if previewable(f.item) {
					a.replyImage(c, t, f, on)
					return
				}
				a.replyDocument(c, t, f)
			})
		})
	})
}

func (a *app) replyDocument(c *chat, t *turn, f sentFile) {
	name := attachment.CleanName(f.item.Name)
	glyph, kind := sentFileKind(f.item.MIME)
	if f.item.MIME == "application/pdf" {
		kind = "PDF"
	}
	busy, problem, run := ui.NewSignal(false), ui.NewSignal(""), a.worker()
	replyFileRow(func() {
		fileTile(tile{
			label: "Preview " + name, name: name, glyph: glyph, busy: busy.Get, ready: func() bool { return true },
			tip: func() string { return name }, detail: func() string { return sentFileDetail(kind, f.item.Size) },
			click: func() {
				if busy.Peek() {
					return
				}
				busy.Set(true)
				problem.Set("")
				read := a.replyReader(c, t, f)
				run(func(ctx context.Context) (func() error, error) {
					data, err := read(ctx)
					return func() error { return a.quickLook(name, data) }, err
				}, func(err error) {
					busy.Set(false)
					problem.Set(replyProblem(err))
				})
			},
		})
		a.replyActions(c, t, f, problem)
	}, problem)
}

func (a *app) quickLook(name string, data []byte) error {
	if a.system.preview == nil {
		return errSentUnavailable
	}
	return a.system.preview(name, data)
}

func replyFileRow(content func(), problem *ui.Signal[string]) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(content)
		replyProblemText(problem)
	})
}

func replyProblemText(problem *ui.Signal[string]) {
	ui.Show(func() bool { return problem.Get() != "" }, func() {
		ui.Text(problem).Style(s.FontSize(12), s.TextColor(colRed))
	})
}

func replyProblem(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errImageTooLarge):
		return "This image is too large to show here. Save a copy to open it."
	case errors.Is(err, errNotConnected):
		return "Can’t load this file: its host isn’t connected."
	default:
		return "Can’t load this file. Try again."
	}
}

func (a *app) replyImage(c *chat, t *turn, f sentFile, on surface) {
	name := attachment.CleanName(f.item.Name)
	shown, failure, problem, run := ui.NewSignal(t.previews[f.index]), ui.NewSignal(""), ui.NewSignal(""), a.worker()
	load := func() {
		failure.Set("")
		read := a.replyReader(c, t, f)
		run(func(ctx context.Context) (func() error, error) {
			data, err := read(ctx)
			if err != nil {
				return nil, err
			}
			image, err := oneAtATime(ctx, func() (*picture, error) { return decodePreview(data, replyImageSide) })
			return func() error {
				t.previews[f.index] = image
				shown.Set(image)
				return nil
			}, err
		}, func(err error) {
			switch {
			case errors.Is(err, errImageTooLarge):
				failure.Set("Too large to show · Save a copy to open it")
			case err != nil:
				failure.Set("Can’t load this file · Click to retry")
			}
		})
	}
	if shown.Peek() == nil {
		ui.Current().Post(load)
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Dynamic(func() {
			image := shown.Get()
			if image == nil {
				unshownImage(name, failure, load)
				return
			}
			pictureButton(image, name, func() { a.enlarge(c, t, f, on) })
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(2)).Children(func() {
			ui.Show(func() bool { return failure.Get() == "" }, func() {
				ui.Text(name).TooltipTruncated().Style(s.FontSize(12), s.TextColor(colMuted), s.SingleLine(true), s.MinWidth(0), s.Margin(0, 6, 0, 0))
			})
			a.replyActions(c, t, f, problem)
		})
		replyProblemText(problem)
	})
}

func unshownImage(name string, failure *ui.Signal[string], load func()) {
	ui.Show(func() bool { return failure.Get() != "" }, func() {
		ui.Row().Style(s.Width(s.Fill)).Children(func() {
			fileTile(tile{
				label: "Load " + name, name: name, glyph: sentImageIcon, busy: func() bool { return false }, ready: func() bool { return true },
				tip: func() string { return name }, detail: failure.Get, click: load,
			})
		})
	}, func() {
		ui.Box().Label("Loading "+name).Style(s.Width(320), s.MaxWidth(s.Percent(100)), s.Height(180), s.Radius(12), s.Background(colStrip), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Spinner().Style(square(16))
		})
	})
}

func pictureButton(image *picture, name string, click func()) {
	width, height := fitPicture(image, contentWidth, replyImageHeight)
	ui.Box().Role(ui.RoleButton).Label("Enlarge "+name).Tooltip("Enlarge").Focusable().Style(
		s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.MinWidth(44), s.MinHeight(44), s.Align(s.Center), s.Justify(s.Center), s.Radius(12), s.Overflow(s.Clip),
		s.BorderWidth(1), s.BorderColor(colRim), s.Background(colStrip), s.Cursor(s.CursorPointer), s.Focused(s.BorderColor(colLink)),
	).OnClick(click).Children(func() {
		ui.Image(image.bitmap).Style(s.Width(width), s.MaxWidth(s.Percent(100)), s.Height(s.Auto), s.AspectRatio(width/height), s.Radius(11))
	})
}

// fitPicture never enlarges beyond the natural size.
func fitPicture(image *picture, maxWidth, maxHeight float32) (width, height float32) {
	scale := min(1, maxWidth/image.width, maxHeight/image.height)
	return max(image.width*scale, 1), max(image.height*scale, 1)
}

func (a *app) replyActions(c *chat, t *turn, f sentFile, problem *ui.Signal[string]) {
	name := attachment.CleanName(f.item.Name)
	window, run := ui.Current(), a.worker()
	busy, copied := ui.NewSignal(false), ui.NewSignal(false)
	start := func(work func(context.Context, []byte) (func() error, error)) {
		if busy.Peek() {
			return
		}
		busy.Set(true)
		problem.Set("")
		read := a.replyReader(c, t, f)
		run(func(ctx context.Context) (func() error, error) {
			data, err := read(ctx)
			if err != nil {
				return nil, err
			}
			return work(ctx, data)
		}, func(err error) {
			busy.Set(false)
			problem.Set(replyProblem(err))
		})
	}
	put := func(data transfer.Data) {
		window.Clipboard().SetData(data)
		copied.Set(true)
		window.After(copiedFor, func() { copied.Set(false) })
	}
	ui.Dynamic(func() {
		glyph := iconCopy
		if copied.Get() {
			glyph = iconCheck
		}
		iconButton(glyph, "Copy "+name, 15, func() {
			if previewable(f.item) {
				start(func(ctx context.Context, data []byte) (func() error, error) {
					data, err := oneAtATime(ctx, func() ([]byte, error) { return asPNG(data) })
					return func() error {
						put(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, data))))
						return nil
					}, err
				})
				return
			}
			start(func(_ context.Context, data []byte) (func() error, error) {
				return func() error { return a.copyFile(name, data, put) }, nil
			})
		})
	})
	iconButton(iconSave, "Save "+name+" as…", 15, func() {
		start(func(_ context.Context, data []byte) (func() error, error) {
			return func() error {
				if a.system.save == nil {
					return errSentUnavailable
				}
				a.system.save(name, data, func(err error) {
					if err != nil {
						problem.Set("Couldn’t save the file: " + err.Error())
					}
				})
				return nil
			}, nil
		})
	})
	ui.Show(busy, func() { ui.Spinner().Label("Loading " + name).Style(square(13)) })
}

// copyFile puts a private copy on the clipboard. It lasts until another file is
// copied or the app quits.
func (a *app) copyFile(name string, data []byte, put func(transfer.Data)) error {
	path, remove, err := stageSentFile("", name, data)
	if err != nil {
		return err
	}
	files, err := transfer.FileData(path)
	if err != nil {
		remove()
		return err
	}
	if a.dropCopy != nil {
		a.dropCopy()
	}
	a.dropCopy = remove
	put(files)
	return nil
}

// enlarge shows an image over the main window: the menu bar panel is too small.
func (a *app) enlarge(c *chat, t *turn, f sentFile, on surface) {
	if on == onGlass {
		a.raise()
		a.reopen(c)
	}
	a.enlarged.Set(&enlargedImage{chat: c, turn: t, file: f})
}

func (a *app) mountImageViewer() {
	ui.DialogFor(a.enlarged, func(x *enlargedImage, panel ui.Element) {
		name := attachment.CleanName(x.file.item.Name)
		problem, shown, run := ui.NewSignal(""), ui.NewSignal(x.turn.previews[x.file.index]), a.worker()
		size := ui.Current().Size()
		panel.Label("Image "+name).Style(stylePopover, s.Padding(0), s.Gap(0), s.MinWidth(320), s.MaxWidth(func() float32 { return size.Get().Width - viewerMargin }),
			s.Overflow(s.Clip), s.TextColor(colText)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(viewerBar), s.NoShrink(true), s.Align(s.Center), s.Gap(4), s.Padding(0, 10, 0, 16)).Children(func() {
				ui.Text(name).TooltipTruncated().Style(s.FontSize(13), s.FontWeight(s.Medium), s.SingleLine(true), s.MinWidth(0))
				ui.Box().Style(s.Grow(1))
				a.replyActions(x.chat, x.turn, x.file, problem)
				iconButton(iconClose, "Close image", 15, func() { a.enlarged.Set(nil) })
			})
			ui.Show(func() bool { return problem.Get() != "" }, func() {
				ui.Text(problem).Style(s.FontSize(12), s.TextColor(colRed), s.Padding(0, 16, 10, 16))
			})
			ui.Dynamic(func() {
				image, room := shown.Get(), size.Get()
				if image == nil {
					return
				}
				width, height := fitPicture(image, max(room.Width-viewerMargin, 1), max(room.Height-viewerMargin-viewerBar, 1))
				ui.Image(image.bitmap).Style(s.AlignSelf(s.Center), s.Width(width), s.Height(height))
			})
		})
		if image := shown.Peek(); image == nil || max(image.width, image.height) <= replyImageSide {
			return
		}
		read := a.replyReader(x.chat, x.turn, x.file)
		run(func(ctx context.Context) (func() error, error) {
			data, err := read(ctx)
			if err != nil {
				return nil, err
			}
			image, err := oneAtATime(ctx, func() (*picture, error) { return decodePreview(data, enlargedSide) })
			return func() error {
				shown.Set(image)
				return nil
			}, err
		}, func(err error) {
			if err != nil {
				problem.Set("Showing a smaller preview: the full image didn’t load.")
			}
		})
	})
}
