package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
	"github.com/egoist/mygo/transfer"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func testPicture(t *testing.T, w, h int) []byte {
	t.Helper()
	picture := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			picture.Set(x, y, color.RGBA{R: uint8(x * 255 / w), G: 90, B: uint8(y * 255 / h), A: 255}) //nolint:gosec // Both are below 256.
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, picture); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// attaching makes the model attach the files one by one, then answer.
func (f *fixture) attaching(paths ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	next := 0
	f.script = func(wire.StreamRequest) string {
		if next == len(paths) {
			return `{"role":"assistant","blocks":[{"type":"text","text":"Everything is attached."}],"stopReason":"stop"}`
		}
		path := paths[next]
		next++
		return fmt.Sprintf(`{"role":"assistant","blocks":[{"type":"tool_call","callId":"attach-%d","name":"attach_file","args":{"path":%q}}],"stopReason":"tool_calls"}`, next, path)
	}
}

func TestReplyFilesShowAfterTheStreamAndAReload(t *testing.T) {
	f := newFixture(t)
	picture := testPicture(t, 640, 360)
	f.write("chart.png", string(picture))
	f.write("report.pdf", "%PDF-1.4 the report")
	f.attaching("chart.png", "report.pdf")
	w := f.open()
	w.send("Show me the chart")
	w.shows("Everything is attached.")
	w.shows("Enlarge chart.png")
	w.shows("Preview report.pdf")
	w.snapshot("reply-files")
	for _, name := range []string{"chart.png", "report.pdf"} {
		if err := os.Remove(filepath.Join(f.project, name)); err != nil {
			t.Fatal(err)
		}
	}

	again := f.open()
	again.shows("Show me the chart")
	again.click("Show me the chart")
	again.shows("Enlarge chart.png")
	again.shows("Preview report.pdf")

	saved := map[string]string{}
	again.app.system.save = func(name string, data []byte, _ func(error)) { saved[name] = string(data) }
	again.click("Save chart.png as…")
	again.until("the saved image", func() bool { return saved["chart.png"] == string(picture) })
	again.click("Save report.pdf as…")
	again.until("the saved document", func() bool { return saved["report.pdf"] == "%PDF-1.4 the report" })

	again.click("Copy chart.png")
	again.until("the image on the clipboard", func() bool {
		data, err := again.ClipboardData().Read(transfer.PNG)
		return err == nil && bytes.Equal(data, picture)
	})
	again.click("Copy report.pdf")
	var paths []string
	again.until("the document on the clipboard", func() bool {
		paths, _ = again.ClipboardData().Files()
		return len(paths) == 1
	})
	if data, err := os.ReadFile(paths[0]); err != nil || filepath.Base(paths[0]) != "report.pdf" || string(data) != "%PDF-1.4 the report" {
		t.Fatalf("copied %q: %q, %v", paths[0], data, err)
	}

	again.click("Enlarge chart.png")
	again.shows("Close image")
	again.snapshot("reply-image-enlarged")
	again.click("Close image")
	again.until("the closed image", func() bool { return !again.HasText("Close image") })

	again.app.close()
	if _, err := os.Stat(paths[0]); !os.IsNotExist(err) {
		t.Fatalf("the copy outlived the app: %v", err)
	}
}

func TestReplyFilesOfAPairedAssistantComeFromItsHost(t *testing.T) {
	f := newFixture(t)
	b := f.box()
	picture := testPicture(t, 320, 200)
	folder := filepath.Join(b.back.dataDir, "assistant-chats", b.id)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "chart.png"), picture, 0o600); err != nil {
		t.Fatal(err)
	}
	f.attaching("chart.png")
	w := f.paired(b)
	w.shows("mini on MiniPC")
	w.click("mini on MiniPC")
	w.send("Show me the chart")
	w.shows("Enlarge chart.png")
	w.snapshot("reply-files-assistant")

	b.stop()
	saved := false
	w.app.system.save = func(string, []byte, func(error)) { saved = true }
	w.click("Save chart.png as…")
	w.shows("Can’t load this file")
	if saved {
		t.Fatal("saved a file without its host")
	}
}

func TestMissingReplyImageIsExplained(t *testing.T) {
	f := newFixture(t)
	f.write("chart.png", string(testPicture(t, 64, 64)))
	f.attaching("chart.png")
	w := f.open()
	w.send("Show me the chart")
	w.shows("Enlarge chart.png")
	copies, err := filepath.Glob(filepath.Join(f.home, "attachments", "*", "chart.png"))
	if err != nil || len(copies) != 1 {
		t.Fatalf("saved copies: %v, %v", copies, err)
	}
	if err = os.Remove(copies[0]); err != nil {
		t.Fatal(err)
	}
	again := f.open()
	again.shows("Show me the chart")
	again.click("Show me the chart")
	again.shows("Can’t load this file · Click to retry")
	again.snapshot("reply-file-missing")
	if again.HasText("Enlarge chart.png") {
		t.Fatal("a missing image can be enlarged")
	}
}

func TestReplyImagePreviewIsBounded(t *testing.T) {
	wide, err := decodePreview(testPicture(t, 3000, 30), replyImageSide)
	if err != nil {
		t.Fatal(err)
	}
	if wide.width != 3000 || wide.height != 30 {
		t.Fatalf("natural size %v×%v", wide.width, wide.height)
	}
	var huge bytes.Buffer
	if err = png.Encode(&huge, image.NewPaletted(image.Rect(0, 0, 9000, 9000), color.Palette{color.Black})); err != nil {
		t.Fatal(err)
	}
	if _, err = decodePreview(huge.Bytes(), replyImageSide); err == nil {
		t.Fatal("decoded an image over the pixel limit")
	}
	if _, err = decodePreview([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"/>`), replyImageSide); err == nil {
		t.Fatal("rendered an SVG as an image")
	}
}

func TestCopiedPhotoBecomesPNG(t *testing.T) {
	var photo bytes.Buffer
	if err := jpeg.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 40, 20)), nil); err != nil {
		t.Fatal(err)
	}
	data, err := asPNG(photo.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if size, err := png.DecodeConfig(bytes.NewReader(data)); err != nil || size.Width != 40 || size.Height != 20 {
		t.Fatalf("copied %+v, %v", size, err)
	}
}

func TestReplyFilesStayApartFromPromptAttachments(t *testing.T) {
	sent, made := runtime.AttachmentItem{Name: "input.txt", Size: 1}, runtime.AttachmentItem{Name: "output.txt", Size: 2}
	turn := savedTurn(1, runtime.TurnItem{RunID: "run", Attachments: []runtime.AttachmentItem{sent}, Outputs: []runtime.AttachmentItem{made}})
	if got := turn.sentFiles.Peek(); len(got) != 1 || got[0] != sent {
		t.Errorf("prompt attachments %+v", got)
	}
	if got := turn.outputs.Peek(); len(got) != 1 || got[0] != made {
		t.Errorf("reply files %+v", got)
	}
}
