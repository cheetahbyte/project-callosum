// Package attach holds the images a user message carries: reading them from
// files and the clipboard, checking them, and storing them in a session.
package attach

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // register the GIF decoder
	_ "image/jpeg" // register the JPEG decoder
	_ "image/png"  // register the PNG decoder
	"os"
	"path/filepath"
	"strings"

	"github.com/cheetahbyte/axon/internal/core"
)

// MaxCount is the most images one message carries.
const MaxCount = 8

// Sniff names the image format of data by its first bytes.
func Sniff(data []byte) (mime, ext string, ok bool) {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png", ".png", true
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		return "image/jpeg", ".jpg", true
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return "image/gif", ".gif", true
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp", ".webp", true
	}
	return "", "", false
}

// FromData checks data and describes it as an image called name.
func FromData(name string, data []byte) (core.Image, error) {
	mime, ext, ok := Sniff(data)
	if !ok {
		return core.Image{}, fmt.Errorf("%s is not a PNG, JPEG, GIF, or WebP image", name)
	}
	img := core.Image{Name: name, MIME: mime, Ext: ext, Data: data}
	if mime == "image/webp" {
		img.Width, img.Height = webpSize(data)
	} else if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		img.Width, img.Height = cfg.Width, cfg.Height
	}
	return img, nil
}

// Load reads the image file at path.
func Load(path string) (core.Image, error) {
	name := filepath.Base(path)
	info, err := os.Stat(path)
	if err != nil {
		return core.Image{}, fmt.Errorf("%s: %s", name, reason(err))
	}
	if !info.Mode().IsRegular() {
		return core.Image{}, fmt.Errorf("%s is not a file", name)
	}
	data, err := os.ReadFile(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return core.Image{}, fmt.Errorf("%s: %s", name, reason(err))
	}
	return FromData(name, data)
}

// webpSize reads the canvas size from the header of a lossy, lossless, or
// extended WebP file, and returns zeros for anything else.
func webpSize(d []byte) (w, h int) {
	if len(d) < 30 {
		return 0, 0
	}
	switch string(d[12:16]) {
	case "VP8 ":
		return int(d[26]) | int(d[27]&0x3f)<<8, int(d[28]) | int(d[29]&0x3f)<<8
	case "VP8L":
		if d[20] != 0x2f {
			return 0, 0
		}
		b := uint32(d[21]) | uint32(d[22])<<8 | uint32(d[23])<<16 | uint32(d[24])<<24
		return int(b&0x3fff) + 1, int(b>>14&0x3fff) + 1
	case "VP8X":
		return (int(d[24]) | int(d[25])<<8 | int(d[26])<<16) + 1, (int(d[27]) | int(d[28])<<8 | int(d[29])<<16) + 1
	}
	return 0, 0
}

// Chips is Chip of each image, numbered from 1.
func Chips(imgs []core.Image) []string {
	out := make([]string, len(imgs))
	for n, i := range imgs {
		out[n] = i.Chip(n + 1)
	}
	return out
}

// WithImageMarkers preserves inline image labels and appends any missing
// labels for messages from callers that attach images separately from text.
func WithImageMarkers(text string, count int) string {
	for n := 1; n <= count; n++ {
		marker := (core.Image{}).Chip(n)
		if strings.Contains(text, marker) {
			continue
		}
		if text != "" && !strings.HasSuffix(text, " ") && !strings.HasSuffix(text, "\n") && !strings.HasSuffix(text, "\t") {
			text += " "
		}
		text += marker
	}
	return text
}

// Store writes the images to blobs and returns the blocks that refer to them.
func Store(blobs core.BlobStore, imgs []core.Image) ([]core.Block, error) {
	if len(imgs) == 0 {
		return nil, nil
	}
	if blobs == nil {
		return nil, errors.New("cannot store images: no blob store")
	}
	out := make([]core.Block, len(imgs))
	for n, i := range imgs {
		name, err := blobs.Put(i.Data, i.Ext)
		if err != nil {
			return nil, fmt.Errorf("cannot store %s: %w", i.Name, err)
		}
		out[n] = core.Block{Type: core.BlockImage, MIME: i.MIME, Blob: name}
	}
	return out, nil
}

// UserMessage is a user message of text followed by the image blocks; empty
// text adds no text block.
func UserMessage(text string, images []core.Block) core.Message {
	m := core.Message{Role: core.RoleUser}
	if text != "" || len(images) == 0 {
		m.Blocks = append(m.Blocks, core.Block{Type: core.BlockText, Text: text})
	}
	m.Blocks = append(m.Blocks, images...)
	return m
}

func reason(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
