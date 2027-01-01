package attach

import (
	"bytes"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

func encode(t *testing.T, format string, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var buf bytes.Buffer
	var err error
	switch format {
	case "png":
		err = png.Encode(&buf, img)
	case "jpeg":
		err = jpeg.Encode(&buf, img, nil)
	case "gif":
		err = gif.Encode(&buf, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func webp(kind string, w, h int) []byte {
	d := make([]byte, 40)
	copy(d, "RIFF")
	copy(d[8:], "WEBP")
	copy(d[12:], kind)
	switch kind {
	case "VP8 ":
		d[26], d[27], d[28], d[29] = byte(w), byte(w>>8), byte(h), byte(h>>8)
	case "VP8L":
		d[20] = 0x2f
		b := uint32(w-1) | uint32(h-1)<<14
		d[21], d[22], d[23], d[24] = byte(b), byte(b>>8), byte(b>>16), byte(b>>24)
	case "VP8X":
		w, h := w-1, h-1
		d[24], d[25], d[26] = byte(w), byte(w>>8), byte(w>>16)
		d[27], d[28], d[29] = byte(h), byte(h>>8), byte(h>>16)
	}
	return d
}

func TestSniff(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		mime string
	}{
		{"png", encode(t, "png", 1, 1), "image/png"},
		{"jpeg", encode(t, "jpeg", 8, 8), "image/jpeg"},
		{"gif", encode(t, "gif", 1, 1), "image/gif"},
		{"webp", webp("VP8 ", 1, 1), "image/webp"},
		{"text", []byte("hello world, not an image"), ""},
		{"empty", nil, ""},
		{"riff but not webp", []byte("RIFF....WAVEfmt "), ""},
		{"truncated png", []byte("\x89PNG"), ""},
	}
	for _, c := range cases {
		mime, _, ok := Sniff(c.data)
		if mime != c.mime || ok != (c.mime != "") {
			t.Errorf("%s: Sniff = %q, %v, want %q", c.name, mime, ok, c.mime)
		}
	}
}

func TestFromDataDimensions(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		w, h int
	}{
		{"png", encode(t, "png", 12, 7), 12, 7},
		{"jpeg", encode(t, "jpeg", 16, 9), 16, 9},
		{"gif", encode(t, "gif", 5, 6), 5, 6},
		{"webp lossy", webp("VP8 ", 300, 200), 300, 200},
		{"webp lossless", webp("VP8L", 1280, 720), 1280, 720},
		{"webp extended", webp("VP8X", 4000, 3000), 4000, 3000},
	}
	for _, c := range cases {
		img, err := FromData("x", c.data)
		if err != nil || img.Width != c.w || img.Height != c.h {
			t.Errorf("%s: %dx%d, %v, want %dx%d", c.name, img.Width, img.Height, err, c.w, c.h)
		}
	}
	trunc := encode(t, "png", 12, 7)[:20]
	if img, err := FromData("x", trunc); err != nil || img.Width != 0 {
		t.Errorf("a PNG with a cut header: %+v, %v, want an image of unknown size", img, err)
	}
}

func TestFromDataFormat(t *testing.T) {
	if _, err := FromData("a.txt", []byte("text")); err == nil || !strings.Contains(err.Error(), "not a PNG") {
		t.Errorf("text: %v", err)
	}
}

func TestLargeImage(t *testing.T) {
	data := append(encode(t, "png", 3, 2), make([]byte, 6<<20)...)
	path := filepath.Join(t.TempDir(), "large.png")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"data", "file"} {
		t.Run(source, func(t *testing.T) {
			var img core.Image
			var err error
			if source == "data" {
				img, err = FromData("large.png", data)
			} else {
				img, err = Load(path)
			}
			if err != nil {
				t.Fatal(err)
			}
			if img.Width != 3 || img.Height != 2 || img.MIME != "image/png" || !bytes.Equal(img.Data, data) {
				t.Fatal("large image metadata or bytes changed")
			}
		})
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "shot.png")
	_ = os.WriteFile(good, encode(t, "png", 3, 2), 0o600)
	img, err := Load(good)
	if err != nil || img.Name != "shot.png" || img.MIME != "image/png" || img.Width != 3 {
		t.Errorf("Load = %+v, %v", img, err)
	}
	for _, p := range []string{filepath.Join(dir, "missing.png"), dir} {
		if _, err := Load(p); err == nil || strings.Contains(err.Error(), "%!") {
			t.Errorf("Load(%s) = %v, want a clean error", p, err)
		}
	}
}

func TestWithImageMarkers(t *testing.T) {
	for _, c := range []struct {
		text  string
		count int
		want  string
	}{
		{"plain text", 0, "plain text"},
		{"", 2, "[Image #1] [Image #2]"},
		{"look", 1, "look [Image #1]"},
		{"before [Image #1] after", 1, "before [Image #1] after"},
		{"[Image #2] first [Image #1] last", 2, "[Image #2] first [Image #1] last"},
		{"[Image #1]\n", 2, "[Image #1]\n[Image #2]"},
	} {
		if got := WithImageMarkers(c.text, c.count); got != c.want {
			t.Errorf("WithImageMarkers(%q, %d) = %q, want %q", c.text, c.count, got, c.want)
		}
	}
}

func TestChip(t *testing.T) {
	cases := []struct {
		img  core.Image
		want string
	}{
		{core.Image{Name: "screenshot.png", Width: 1280, Height: 720, Data: make([]byte, 245*1024)}, "[Image #1]"},
		{core.Image{Name: "tiny.gif", Data: make([]byte, 90)}, "[Image #1]"},
		{core.Image{Name: "big.jpg", Width: 4, Height: 3, Data: make([]byte, 3<<20+512<<10)}, "[Image #1]"},
		{core.Image{Name: "a\x1b[31m\nb.png", Data: make([]byte, 1)}, "[Image #1]"},
	}
	for _, c := range cases {
		if got := c.img.Chip(1); got != c.want {
			t.Errorf("Chip = %q, want %q", got, c.want)
		}
	}
	chips := Chips([]core.Image{{Name: "a"}, {Name: "b"}})
	if chips[0] != "[Image #1]" || chips[1] != "[Image #2]" {
		t.Errorf("Chips = %q", chips)
	}
}
