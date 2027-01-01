package files

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
	"github.com/cheetahbyte/axon/internal/tools"
)

func TestImageReturnsBlobWithDetectedFormat(t *testing.T) {
	dir := t.TempDir()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 2, 1))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "snapshot.jpg"), data.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	blobs := session.Create(t.TempDir(), dir, "").Blobs()
	tool, ok := tools.Get("image")
	if !ok {
		t.Fatal("image is not registered")
	}
	result := tool.Run(t.Context(), core.ToolEnv{Cwd: dir, Blobs: blobs}, []byte(`{"path":"snapshot.jpg"}`))
	if result.IsError || len(result.Blocks) != 1 {
		t.Fatalf("result = %+v, want one image block", result)
	}
	block := result.Blocks[0]
	if block.Type != core.BlockImage || block.MIME != "image/png" || filepath.Ext(block.Blob) != ".png" {
		t.Fatalf("block = %+v, want a PNG blob reference", block)
	}
	stored, err := blobs.Get(block.Blob)
	if err != nil || !bytes.Equal(stored, data.Bytes()) {
		t.Fatalf("stored image differs from source: %v", err)
	}
}

func TestImageRejectsTextRenamedAsPNG(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.png"), []byte("not an image"), 0o600); err != nil {
		t.Fatal(err)
	}
	blobs := session.Create(t.TempDir(), dir, "").Blobs()
	result := (imageTool{}).Run(t.Context(), core.ToolEnv{Cwd: dir, Blobs: blobs}, []byte(`{"path":"notes.png"}`))
	if !result.IsError || len(result.Blocks) != 1 || result.Blocks[0].Type != core.BlockText || !strings.Contains(result.Blocks[0].Text, "is not a PNG, JPEG, GIF, or WebP image") {
		t.Fatalf("result = %+v, want a non-image error", result)
	}
}
