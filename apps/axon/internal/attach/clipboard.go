package attach

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
)

// ErrNoImage means the clipboard holds no image.
var ErrNoImage = errors.New("no image on the clipboard")

// clipboardTimeout bounds one clipboard read; it runs only while one does.
const clipboardTimeout = 5 * time.Second

// ReadClipboard returns the image on the system clipboard, or ErrNoImage.
func ReadClipboard() (core.Image, error) {
	ctx, cancel := context.WithTimeout(context.Background(), clipboardTimeout)
	defer cancel()
	var data []byte
	var err error
	if runtime.GOOS == "darwin" {
		data, err = darwinClipboard(ctx)
	} else {
		data, err = linuxClipboard(ctx)
	}
	if err != nil {
		return core.Image{}, err
	}
	return FromData("clipboard.png", data)
}

const darwinWrite = `on run argv
	set d to the clipboard as «class %s»
	set f to open for access POSIX file (item 1 of argv) with write permission
	set eof f to 0
	write d to f
	close access f
end run`

func darwinClipboard(ctx context.Context) ([]byte, error) {
	dir, err := os.MkdirTemp("", "axon-clip-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	if _, err := exec.LookPath("osascript"); err != nil {
		return nil, errors.New("osascript not found")
	}
	png := filepath.Join(dir, "clip.png")
	if err := osascript(ctx, "PNGf", png); err == nil {
		return root.ReadFile("clip.png")
	} else if ctx.Err() != nil {
		return nil, errors.New("reading the clipboard timed out")
	}
	tiff := filepath.Join(dir, "clip.tiff")
	if err := osascript(ctx, "TIFF", tiff); err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("reading the clipboard timed out")
		}
		return nil, ErrNoImage
	}
	if err := exec.CommandContext(ctx, "sips", "-s", "format", "png", tiff, "--out", png).Run(); err != nil { // #nosec G204 -- fixed sips command operating on private temp files
		return nil, errors.New("converting the clipboard image failed")
	}
	return root.ReadFile("clip.png")
}

func osascript(ctx context.Context, class, path string) error {
	script := []byte(fmt.Sprintf(darwinWrite, class))
	cmd := exec.CommandContext(ctx, "osascript", "-", path) // #nosec G204 -- fixed osascript command writing to private temp file
	cmd.Stdin = bytes.NewReader(script)
	return cmd.Run()
}

func linuxClipboard(ctx context.Context) ([]byte, error) {
	tools := [][]string{
		{"wl-paste", "--type", "image/png"},
		{"xclip", "-selection", "clipboard", "-t", "image/png", "-o"},
	}
	found := false
	for _, t := range tools {
		if _, err := exec.LookPath(t[0]); err != nil {
			continue
		}
		found = true
		out, err := exec.CommandContext(ctx, t[0], t[1:]...).Output() // #nosec G204 -- hardcoded wl-paste/xclip commands above
		if ctx.Err() != nil {
			return nil, errors.New("reading the clipboard timed out")
		}
		if err == nil && len(out) > 0 {
			return out, nil
		}
	}
	if !found {
		return nil, errors.New("no clipboard tool found: install wl-clipboard or xclip")
	}
	return nil, ErrNoImage
}
