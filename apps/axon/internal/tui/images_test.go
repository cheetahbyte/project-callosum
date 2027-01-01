package tui

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func writePNG(t *testing.T, path string, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// recorder collects what Images sends to the terminal.
type recorder struct{ bytes.Buffer }

func (r *recorder) write(p []byte) { _, _ = r.Write(p) }

func TestFitCellsKeepsAspectWithinBounds(t *testing.T) {
	cases := []struct {
		name               string
		pw, ph, maxC, maxR int
		wantCols, wantRows int
	}{
		{"natural size fits", 100, 40, 80, 20, 10, 2},
		{"shrunk to width", 1600, 800, 80, 20, 80, 20},
		{"capped by rows, width follows", 400, 2000, 80, 20, 8, 20},
		{"tiny picture still one cell", 1, 1, 80, 20, 1, 1},
	}
	for _, c := range cases {
		cols, rows := fitCells(c.pw, c.ph, 10, 20, c.maxC, c.maxR)
		if cols != c.wantCols || rows != c.wantRows {
			t.Errorf("%s: got %dx%d, want %dx%d", c.name, cols, rows, c.wantCols, c.wantRows)
		}
	}
}

func TestPlaceholderRowsNameImageRowAndWidth(t *testing.T) {
	rows := placeholderRows(0x010203, 5, 3)
	if len(rows) != 3 {
		t.Fatalf("rows = %d", len(rows))
	}
	for r, row := range rows {
		if !strings.HasPrefix(row, "\x1b[38;2;1;2;3m"+placeholder+string(rowDiacritics[r])+string(rowDiacritics[0])) {
			t.Errorf("row %d does not name image 0x010203 at row %d column 0: %q", r, r, row)
		}
		if w := displayWidth(row); w != 5 {
			t.Errorf("row %d width = %d, want 5", r, w)
		}
	}
}

func TestTransmitPNGChunksDecodeToTheFile(t *testing.T) {
	data := bytes.Repeat([]byte{0xAB}, 10000) // 13,336 base64 bytes: four chunks
	seq := string(transmitPNG(7, data))
	parts := regexp.MustCompile(`\x1b_G([^;]*);([^\x1b]*)\x1b\\`).FindAllStringSubmatch(seq, -1)
	if len(parts) != 4 {
		t.Fatalf("chunks = %d, want 4", len(parts))
	}
	if !strings.Contains(parts[0][1], "a=t") || !strings.Contains(parts[0][1], "i=7") || !strings.Contains(parts[0][1], "q=2") {
		t.Errorf("first chunk control = %q", parts[0][1])
	}
	var payload strings.Builder
	for i, p := range parts {
		if len(p[2]) > imageChunk {
			t.Errorf("chunk %d has %d bytes", i, len(p[2]))
		}
		more := "m=1"
		if i == len(parts)-1 {
			more = "m=0"
		}
		if !strings.Contains(p[1], more) {
			t.Errorf("chunk %d control = %q, want %s", i, p[1], more)
		}
		payload.WriteString(p[2])
	}
	got, err := base64.StdEncoding.DecodeString(payload.String())
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("payload does not decode to the file (err %v)", err)
	}
}

func TestImageParagraphRendersPlaceholdersAndSendsOnce(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "shot.png"), 100, 40)
	rec := &recorder{}
	im := NewImages(rec.write, 10, 20)
	im.SetDir(dir)

	render := func() []string {
		m := NewMarkdown(80)
		m.SetImages(im)
		return append(m.Write("![shot](shot.png)\n\nafter\n"), m.Flush()...)
	}
	out := render()
	if len(out) < 2 || !strings.Contains(out[0], placeholder) || !strings.Contains(out[1], placeholder) {
		t.Fatalf("want two placeholder rows first, got %q", plainAll(out))
	}
	if last := stripStyles(out[len(out)-1]); last != "after" {
		t.Errorf("last row = %q, want the following paragraph", last)
	}
	sent := rec.String()
	if strings.Count(sent, "a=t") != 1 || strings.Count(sent, "a=p,U=1") != 1 {
		t.Fatalf("want one transmission and one virtual placement, got %q", sent)
	}

	rec.Reset()
	render()
	if rec.Len() != 0 {
		t.Errorf("rendering the same image again sent %q", rec.String())
	}
}

func TestJPEGIsSentAsPNG(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 30, 30)), nil); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "p.jpg"), buf.Bytes(), 0o600)
	rec := &recorder{}
	im := NewImages(rec.write, 10, 20)
	if rows := im.Rows(filepath.Join(dir, "p.jpg"), 80); len(rows) == 0 {
		t.Fatal("no rows for a JPEG")
	}
	m := regexp.MustCompile(`a=t[^;]*;([^\x1b]*)`).FindStringSubmatch(rec.String())
	if m == nil {
		t.Fatal("no transmission")
	}
	head, _ := base64.StdEncoding.DecodeString(m[1][:12])
	if !bytes.HasPrefix(head, []byte("\x89PNG")) {
		t.Errorf("transmitted data is not PNG: % x", head)
	}
}

func TestImagesFallBackToText(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "a.png"), 10, 10)
	_ = os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not an image"), 0o600)
	cases := []struct{ name, md, want string }{
		{"image inside prose", "see ![a](a.png) here\n", "see [image: a] here"},
		{"missing file", "![gone](nope.png)\n", "[image: gone]"},
		{"not an image", "![t](notes.txt)\n", "[image: t]"},
		{"remote URL", "![r](https://example.com/a.png)\n", "[image: r]"},
	}
	for _, c := range cases {
		rec := &recorder{}
		im := NewImages(rec.write, 10, 20)
		im.SetDir(dir)
		m := NewMarkdown(80)
		m.SetImages(im)
		out := plainAll(append(m.Write(c.md), m.Flush()...))
		if len(out) != 1 || out[0] != c.want {
			t.Errorf("%s: got %q, want %q", c.name, out, c.want)
		}
		if rec.Len() != 0 {
			t.Errorf("%s: sent %q", c.name, rec.String())
		}
	}
}

func TestPendingPreviewDoesNotSendImages(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "a.png"), 10, 10)
	rec := &recorder{}
	im := NewImages(rec.write, 10, 20)
	im.SetDir(dir)
	m := NewMarkdown(80)
	m.SetImages(im)
	m.Write("![a](a.png)\n")
	if p := plainAll(m.Pending()); len(p) != 1 || p[0] != "[image: a]" {
		t.Errorf("pending = %q", p)
	}
	if rec.Len() != 0 {
		t.Errorf("preview sent %q", rec.String())
	}
}

func TestGraphicsTerminalDetection(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"rex", map[string]string{"TERM_PROGRAM": "rex"}, true},
		{"ghostty", map[string]string{"TERM_PROGRAM": "ghostty"}, true},
		{"kitty by TERM", map[string]string{"TERM": "xterm-kitty"}, true},
		{"apple terminal", map[string]string{"TERM_PROGRAM": "Apple_Terminal"}, false},
		{"inside tmux", map[string]string{"TERM_PROGRAM": "ghostty", "TMUX": "/tmp/tmux"}, false},
	}
	for _, c := range cases {
		if got := GraphicsTerminal(func(k string) string { return c.env[k] }); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}
