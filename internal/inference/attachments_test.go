package inference

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
)

func TestAttachedImageReachesSomaByHashAndCountsTowardTheContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(path, []byte("image bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	files := []Attachment{{Name: "shot.png", MIME: "image/png", Path: path, Size: 11, Image: true}}
	msgs, size, err := buildContext(nil, "", "look", files, nil)
	if err != nil {
		t.Fatal(err)
	}
	blocks := msgs[0].Blocks
	if len(msgs) != 1 || len(blocks) != 3 || blocks[0].Text != "look" || blocks[2].Type != soma.BlockImage {
		t.Fatalf("message = %+v, want prompt, file list and image", msgs)
	}
	if size < imageContextBytes {
		t.Errorf("size = %d, want the image counted", size)
	}

	f := newFixture(t, scripted(reply("a picture", soma.StopEnd, nil)))
	ctx, cancel := deadlineCtx(t, 5*time.Second)
	defer cancel()
	if _, err := RunDurable(ctx, f.config(), "look", nil, Durable{RunID: "r", Recorder: newFakeStore(), Attachments: files}); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("image bytes"))
	if got := f.bodies[0].Blobs[path]; got != hex.EncodeToString(sum[:]) {
		t.Errorf("blob = %q, want the image's hash", got)
	}
}
