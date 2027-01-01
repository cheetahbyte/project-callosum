package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

func callosumTestImage(data string) core.Image {
	return core.Image{Name: "clipboard.png", MIME: "image/png", Ext: ".png", Data: []byte(data)}
}

func expectImageFiles(t *testing.T, want int) {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join(os.TempDir(), "axon-images-*"))
	if err != nil || len(dirs) != want {
		t.Fatalf("image folders = %q, %v; want %d", dirs, err, want)
	}
}

func startCallosumImageSession(t *testing.T) (*callosumHost, *callosumSession) {
	t.Helper()
	h, s := startCallosumSession(t)
	t.Setenv("TMPDIR", t.TempDir())
	return h, s
}

func (h *callosumHost) expectReceived(t *testing.T, want ...string) {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if got := string(bytes.Join(h.received, []byte("|"))); got != strings.Join(want, "|") {
		t.Fatalf("the host read %q, want %q", got, want)
	}
}

func TestCallosumSendsImagesAndRemovesItsCopies(t *testing.T) {
	h, s := startCallosumImageSession(t)
	if err := s.Prompt(t.Context(), "", []core.Image{callosumTestImage("first"), callosumTestImage("second")}); err != nil {
		t.Fatal(err)
	}
	if req := callosumReceive(t, h.starts, "start"); req.Prompt != "[Image #1] [Image #2]" {
		t.Fatalf("prompt = %q", req.Prompt)
	}
	h.expectReceived(t, "first", "second")
	expectImageFiles(t, 0)
}

func TestCallosumImageFilesArePrivate(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	files, err := writeCallosumImages([]core.Image{callosumTestImage("secret")})
	if err != nil {
		t.Fatal(err)
	}
	defer files.remove()
	for path, want := range map[string]os.FileMode{files.dir: 0o700, files.paths[0]: 0o600} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v; want mode %o", path, info, err, want)
		}
	}
}

func TestCallosumResendsTheSameImagesAfterALostResponse(t *testing.T) {
	h, s := startCallosumImageSession(t)
	h.dropStart = 2
	images := []core.Image{callosumTestImage("pixels")}
	if err := s.Prompt(t.Context(), "look", images); err == nil || !strings.Contains(err.Error(), "may have accepted") {
		t.Fatalf("err = %v", err)
	}
	expectImageFiles(t, 1)
	first := callosumReceive(t, h.starts, "start")
	callosumReceive(t, h.starts, "resend")
	if err := s.Prompt(t.Context(), "look", images); err != nil {
		t.Fatal(err)
	}
	again := callosumReceive(t, h.starts, "confirmation")
	if again.RequestID != first.RequestID || strings.Join(again.Attachments, "|") != strings.Join(first.Attachments, "|") {
		t.Fatalf("resent %+v, want %+v", again, first)
	}
	h.expectReceived(t, "pixels")
	expectImageFiles(t, 0)
}

func TestCallosumDifferentImageIsANewRequest(t *testing.T) {
	h, s := startCallosumImageSession(t)
	h.dropStart = 2
	if err := s.Prompt(t.Context(), "look", []core.Image{callosumTestImage("old")}); err == nil {
		t.Fatal("an unconfirmed start succeeded")
	}
	first := callosumReceive(t, h.starts, "start")
	callosumReceive(t, h.starts, "resend")
	if err := s.Prompt(t.Context(), "look", []core.Image{callosumTestImage("new")}); err != nil {
		t.Fatal(err)
	}
	if again := callosumReceive(t, h.starts, "new start"); again.RequestID == first.RequestID {
		t.Fatal("another image reused the request")
	}
	h.expectReceived(t, "new")
	expectImageFiles(t, 0)
}

func TestCallosumCloseRemovesUnconfirmedImages(t *testing.T) {
	h, s := startCallosumImageSession(t)
	h.dropStart = 2
	if err := s.Prompt(t.Context(), "look", []core.Image{callosumTestImage("pixels")}); err == nil {
		t.Fatal("an unconfirmed start succeeded")
	}
	expectImageFiles(t, 1)
	_ = s.Close()
	expectImageFiles(t, 0)
}

func expectImageRefusal(t *testing.T, h *callosumHost, s *callosumSession, img core.Image, want string) {
	t.Helper()
	if err := s.Prompt(t.Context(), "look", []core.Image{img}); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if len(h.starts) != 0 {
		t.Fatal("the prompt reached the host")
	}
	expectImageFiles(t, 0)
	if err := s.Prompt(t.Context(), "text", nil); err != nil {
		t.Fatalf("a text prompt after the refusal: %v", err)
	}
}

func TestCallosumOldHostRefusesImages(t *testing.T) {
	h, _ := startCallosumImageSession(t)
	h.textOnly = true
	c, err := client.Open(t.Context(), client.Options{Socket: h.socket})
	if err != nil {
		t.Fatal(err)
	}
	s := newCallosumSession(t.Context(), c)
	t.Cleanup(func() { _ = s.Close() })
	expectImageRefusal(t, h, s, callosumTestImage("pixels"), "update callosum")
}

func TestCallosumTextOnlyModelRefusesImages(t *testing.T) {
	h, s := startCallosumImageSession(t)
	if _, err := s.ModelCatalog(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetModel(t.Context(), "demo/team/m"); err != nil {
		t.Fatal(err)
	}
	expectImageRefusal(t, h, s, callosumTestImage("pixels"), "demo/team/m does not take images")
}

func TestCallosumRefusesAnImageTheModelWouldNotSee(t *testing.T) {
	h, s := startCallosumImageSession(t)
	expectImageRefusal(t, h, s, callosumTestImage(strings.Repeat("x", callosumImageBytes+1)), "larger than 5 MB")
}

func (c *conversation) pasteImage(t *testing.T, data string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(path, []byte("\x89PNG\r\n\x1a\n"+data), 0o600); err != nil {
		t.Fatal(err)
	}
	c.press(tui.Key{Paste: path})
	c.await("the image marker", func(v shownView) bool { return strings.Contains(v.box, "[Image #1]") })
}

func TestCallosumRefusedStartReturnsTextAndImage(t *testing.T) {
	h, c := startCallosumConversation(t)
	t.Setenv("TMPDIR", t.TempDir())
	h.frames <- completed(1)
	c.await("the end", func(v shownView) bool { return v.status == "done" })
	h.mu.Lock()
	h.refuse = true
	h.mu.Unlock()
	c.typeText("look ")
	c.pasteImage(t, "pixels")
	c.press(tui.Key{Name: "enter"})
	callosumReceive(t, h.starts, "refused start")
	c.await("the returned draft", func(v shownView) bool {
		return strings.Contains(v.transcript, "start refused") && strings.Contains(v.box, "look [Image #1]")
	})
	expectImageFiles(t, 0)
	h.mu.Lock()
	h.refuse = false
	h.mu.Unlock()
	c.press(tui.Key{Name: "enter"})
	callosumReceive(t, h.starts, "second start")
	h.expectReceived(t, "\x89PNG\r\n\x1a\npixels")
}

func TestCallosumImagesDuringARun(t *testing.T) {
	h, c := startCallosumConversation(t)
	c.typeText("look ")
	c.pasteImage(t, "pixels")
	c.press(tui.Key{Name: "enter"})
	v := c.await("the explanation", func(v shownView) bool { return strings.Contains(v.transcript, "corrections take text only") })
	if !strings.Contains(v.box, "look [Image #1]") || len(h.steers) != 0 {
		t.Fatalf("box %q, %d corrections sent", v.box, len(h.steers))
	}
	c.press(tui.Key{Name: "enter", Alt: true})
	c.await("the held follow-up", func(shownView) bool { return strings.Contains(c.queueText(), "look [Image #1]") })
	c.expectNoStart(h)
	h.frames <- completed(1)
	if req := callosumReceive(t, h.starts, "follow-up"); !strings.Contains(req.Prompt, "look") {
		t.Fatalf("prompt = %q", req.Prompt)
	}
	h.expectReceived(t, "\x89PNG\r\n\x1a\npixels")
}
