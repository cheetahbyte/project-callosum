package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
)

func composerDrop(box ui.Element, c *chat, content func()) {
	over := ui.NewSignal(false)
	box.OnFileDrop(func(paths []string) { addFiles(c, paths) }).OnFileDragOver(over.Set).Children(func() {
		content()
		ui.Show(over, func() {
			ui.Row().PassThrough(true).Style(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0), s.ZIndex(5), s.Radius(18),
				s.Background(colBadge), s.BorderWidth(2), s.BorderColor(colBlue), s.TextColor(colLink), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
				ui.Icon(iconAttach.get()).Style(square(18))
				ui.Text("Drop files to attach").Style(s.FontSize(13), s.FontWeight(s.Semibold))
			})
		})
	})
}

func attachmentLimit() string {
	return fmt.Sprintf("A message can have up to %d attachments.", attachment.MaxFiles)
}

func mergeFiles(first, more []string) []string {
	paths := slices.Clone(first)
	for _, path := range more {
		if !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	return paths
}

func addFiles(c *chat, paths []string) {
	if len(paths) == 0 {
		return
	}
	files := slices.Clone(c.files.Peek())
	var problems []string
	for _, path := range paths {
		path = filepath.Clean(path)
		if slices.Contains(files, path) {
			continue
		}
		if len(files) >= attachment.MaxFiles {
			problems = append(problems, attachmentLimit())
			break
		}
		if err := checkDraftFile(path); err != nil {
			problems = append(problems, err.Error())
			continue
		}
		files = append(files, path)
	}
	c.files.Set(files)
	c.attachmentProblem.Set(strings.Join(problems, "\n"))
}

func checkDraftFile(path string) error {
	refuse := func(reason string) error {
		return &attachment.Error{Name: attachment.CleanName(filepath.Base(path)), Reason: reason}
	}
	if !filepath.IsAbs(path) {
		return refuse("its path is not absolute")
	}
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return refuse("the file does not exist")
	case err != nil:
		return refuse("the file cannot be read")
	case !info.Mode().IsRegular():
		return refuse("it is not a regular file")
	case info.Size() == 0:
		return refuse("the file is empty")
	case info.Size() > attachment.MaxBytes:
		return refuse(attachment.TooLarge)
	default:
		return nil
	}
}

func (a *app) pasteAttachment(c *chat, clipboard ui.Clipboard, text string) bool {
	if c.side != nil {
		return false
	}
	formats := clipboard.Formats()
	if slices.Contains(formats, transfer.FileList) || slices.Contains(formats, transfer.URIList) {
		if paths, err := clipboard.Data(transfer.FileList, transfer.URIList).Files(); err == nil && len(paths) > 0 {
			addFiles(c, paths)
			return true
		}
	}
	if text != "" || !slices.Contains(formats, transfer.PNG) {
		return false
	}
	if len(c.files.Peek()) >= attachment.MaxFiles {
		c.attachmentProblem.Set(attachmentLimit())
		return true
	}
	png, err := clipboard.Data(transfer.PNG).Read(transfer.PNG)
	switch {
	case err != nil || len(png) == 0:
		c.attachmentProblem.Set("Could not read the copied image.")
	case len(png) > attachment.MaxBytes:
		c.attachmentProblem.Set("Could not attach the copied image: " + attachment.TooLarge + ".")
	default:
		path, err := a.stagePastedImage(png)
		if err != nil {
			c.attachmentProblem.Set("Could not save the copied image.")
		} else {
			addFiles(c, []string{path})
		}
	}
	return true
}

func (a *app) stagePastedImage(png []byte) (string, error) {
	if a.pasteDir == "" {
		dir, err := os.MkdirTemp("", "callosum-paste-*")
		if err != nil {
			return "", err
		}
		a.pasteDir = dir
	}
	dir, err := os.MkdirTemp(a.pasteDir, "image-*")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "Pasted image.png")
	if err := os.WriteFile(path, png, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return path, nil
}

func attachments(c *chat) {
	ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(96)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
			ui.For(c.files, func(path string) string { return path }, func(path string) {
				name := filepath.Base(path)
				ui.Row().Tooltip(name).Style(s.Align(s.Center), s.Gap(5), s.Height(27), s.MaxWidth(s.Percent(100)), s.Padding(0, 4, 0, 8), s.Radius(8), s.Background(colOutline)).Children(func() {
					ui.Icon(iconAttach.get()).Style(square(13), s.NoShrink(true), s.TextColor(colMuted))
					ui.Text(name).Style(s.FontSize(12), s.MaxWidth(175), s.MinWidth(0), s.SingleLine(true))
					ui.Box().Role(ui.RoleButton).Label("Remove "+name).Style(square(18), s.NoShrink(true), s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.Hover(s.Background(colOver))).OnClick(func() {
						c.files.Set(slices.DeleteFunc(slices.Clone(c.files.Peek()), func(x string) bool { return x == path }))
						c.attachmentProblem.Set("")
					}).Children(func() { ui.Icon(iconClose.get()).Style(square(12)) })
				})
			})
		})
	})
}
