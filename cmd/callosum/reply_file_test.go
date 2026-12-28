//go:build darwin || linux

package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestPairedReplyFileOutlivesComputer(t *testing.T) {
	dir, home := workspace(t)
	const name = "demo-1635.png"
	writeFile(t, name, "wrong machine")
	var fileData bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 640, 480))
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	copy(img.Pix, "do-not-leak")
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	if err := enc.Encode(&fileData, img); err != nil {
		t.Fatal(err)
	}
	if fileData.Len() <= 1<<20 {
		t.Fatal("expected image spanning multiple Computer frames")
	}
	model := newScripted(t, func(n int, req wire.Request) string {
		if n == 0 {
			return calls("", callBlock("publish", "attach_file", `{"path":"demo-1635.png"}`))
		}
		if strings.Contains(lastMessage(req).Text(), "do-not-leak") {
			t.Error("file contents reached the model")
		}
		return answer("See attached.", "")
	})
	env := append(model.env(), "CALLOSUM_HOME="+home, "HOME="+t.TempDir(), "PATH="+os.Getenv("PATH"))
	var id string
	t.Run("produce", func(t *testing.T) {
		guest := t.TempDir()
		machine := pairSessionComputer(t, home, guest) + "/work"
		if err := os.WriteFile(filepath.Join(guest, name), fileData.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		startSessionHost(t, dir, env)
		out, diag, status := runChild(t, dir, env, "--machine", machine, "--", "Send the generated file")
		if status != 0 || out != "See attached." || strings.Contains(diag, "do-not-leak") {
			t.Fatalf("unexpected result: status %d", status)
		}
		id = field(t, diag, "conversation=")
	})
	if id == "" {
		t.Fatal("no saved conversation")
	}
	data, _, status := runChild(t, dir, env, "read", "conversation", id)
	var view runtime.ConversationView
	if status != 0 || json.Unmarshal([]byte(data), &view) != nil || len(view.Turns) != 1 || len(view.Turns[0].Outputs) != 1 {
		t.Fatalf("missing reply file after host and Computer exit (status %d)", status)
	}
	file := view.Turns[0].Outputs[0]
	if file.Name != name || !file.Image || file.MIME != "image/png" || file.Path != "" || file.Size != int64(fileData.Len()) || len(view.Turns[0].Attachments) != 0 || strings.Contains(data, "do-not-leak") {
		t.Fatal("unexpected reply metadata, input or leaked content")
	}
	copyData, err := hostRuntime().ReadReplyFile(t.Context(), id, view.Turns[0].RunID, 0)
	if err != nil || !bytes.Equal(copyData, fileData.Bytes()) {
		t.Fatalf("saved image changed after disconnect (%d bytes): %v", len(copyData), err)
	}
}
