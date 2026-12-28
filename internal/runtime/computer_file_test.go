package runtime_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func writeFixture(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFetchComputerFileReadsOnlyTheSelectedComputer(t *testing.T) {
	h, dataDir := newPairedHost(t)
	first, second := t.TempDir(), t.TempDir()
	want := append(fixturePNG(t), bytes.Repeat([]byte{0, 0xff, 3}, attachment.MaxBytes/3)...)[:attachment.MaxBytes]
	writeFixture(t, first, "shot.png", []byte("first"))
	writeFixture(t, h.workspace, "shot.png", []byte("local"))
	writeFixture(t, second, "shot.png", want)
	h.connectNative(t, "first", first, nil)
	id := h.connectNative(t, "second", second, nil)
	item, err := runtime.FetchComputerFile(deadline(t), dataDir, id, remoteWorkspace, "shot.png")
	if err != nil {
		t.Fatal(err)
	}
	if item.Name != "shot.png" || item.MIME != "image/png" || !bytes.Equal(item.Data(), want) {
		t.Errorf("fetched %q %q with %d bytes", item.Name, item.MIME, len(item.Data()))
	}
	for _, path := range []string{"../shot.png", filepath.Join(second, "shot.png"), "missing"} {
		if item, err := runtime.FetchComputerFile(deadline(t), dataDir, id, remoteWorkspace, path); err == nil || item.Data() != nil {
			t.Errorf("%q accepted", path)
		} else if strings.Contains(err.Error(), second) {
			t.Errorf("error discloses a host path: %v", err)
		}
	}
	if _, err := runtime.FetchComputerFile(deadline(t), dataDir, id, "other", "shot.png"); err == nil {
		t.Error("another workspace accepted")
	}
}

func TestFetchComputerFileHasNoFallback(t *testing.T) {
	h, dataDir := newPairedHost(t)
	writeFixture(t, h.workspace, "a", []byte("local"))
	dir := t.TempDir()
	writeFixture(t, dir, "a", []byte("other"))
	h.connectNative(t, "awake", dir, nil)
	off, _ := h.pair(t, "asleep")
	legacy, state := h.pair(t, "legacy")
	h.startAgent(t, legacy, state, dir)
	for name, id := range map[string]string{"disconnected": off, "without capability": legacy, "unknown": "cmp_unknown"} {
		if item, err := runtime.FetchComputerFile(deadline(t), dataDir, id, remoteWorkspace, "a"); err == nil || item.Data() != nil {
			t.Errorf("%s computer returned a file", name)
		}
	}
	if _, err := runtime.FetchComputerFile(deadline(t), t.TempDir(), off, remoteWorkspace, "a"); err == nil {
		t.Error("fetched without a hub")
	}
}

func scriptedChunks(content []byte) (first, second computer.FileChunk) {
	sum := sha256.Sum256(content)
	first = computer.FileChunk{Source: "s", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content)), Data: content[:computer.FileChunkBytes]}
	second = computer.FileChunk{Source: "s", Size: first.Size, Offset: computer.FileChunkBytes, Data: content[computer.FileChunkBytes:]}
	return first, second
}

func TestFetchComputerFileRefusesInconsistentReplies(t *testing.T) {
	content := bytes.Repeat([]byte("x"), computer.FileChunkBytes+5)
	for name, change := range map[string]func(first, second *computer.FileChunk){
		"intact":         func(_, _ *computer.FileChunk) {},
		"other source":   func(_, s *computer.FileChunk) { s.Source = "t" },
		"no source":      func(f, s *computer.FileChunk) { f.Source, s.Source = "", "" },
		"replayed chunk": func(f, s *computer.FileChunk) { *s = *f },
		"other size":     func(_, s *computer.FileChunk) { s.Size++ },
		"short chunk":    func(_, s *computer.FileChunk) { s.Data = s.Data[1:] },
		"damaged":        func(_, s *computer.FileChunk) { s.Data = []byte("xxxxy") },
		"no digest":      func(f, _ *computer.FileChunk) { f.SHA256 = "" },
		"over the limit": func(f, s *computer.FileChunk) { f.Size, s.Size = attachment.MaxBytes+1, attachment.MaxBytes+1 },
	} {
		t.Run(name, func(t *testing.T) {
			first, second := scriptedChunks(content)
			change(&first, &second)
			replies := []computer.FileChunk{first, second}
			data, err := computer.FetchFile(deadline(t), "a", func(context.Context, json.RawMessage) (json.RawMessage, error) {
				if len(replies) == 0 {
					return nil, errors.New("too many requests")
				}
				next := replies[0]
				replies = replies[1:]
				return json.Marshal(next)
			})
			if name == "intact" {
				if err != nil || !bytes.Equal(data, content) {
					t.Errorf("intact file: %d bytes, %v", len(data), err)
				}
			} else if err == nil || data != nil {
				t.Error("accepted")
			}
		})
	}
}

func (h *computerHost) dialFilePeer(t *testing.T, id, state string) *computer.Conn {
	t.Helper()
	ident, err := computer.LoadOrCreateIdentity(state, "peer")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := (&tls.Dialer{Config: computer.ClientTLS(ident, h.hub.Fingerprint())}).DialContext(t.Context(), "tcp", h.addr)
	if err != nil {
		t.Fatal(err)
	}
	conn := computer.NewConn(raw)
	t.Cleanup(func() { _ = conn.Close() })
	if err = conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err = conn.Write(computer.Frame{Type: computer.TypeHello, Protocol: computer.ProtocolVersion, Capabilities: []computer.Capability{
		{Name: computer.CapFile, Workspace: remoteWorkspace, ReadOnly: true},
	}}); err != nil {
		t.Fatal(err)
	}
	if f, err := conn.Read(computer.MaxFrameBytes); err != nil || f.Type != computer.TypeWelcome {
		t.Fatalf("welcome: %+v, %v", f, err)
	}
	h.awaitConnected(t, id, true)
	return conn
}

func nextOperation(t *testing.T, conn *computer.Conn) computer.Frame {
	t.Helper()
	for {
		f, err := conn.Read(computer.MaxFrameBytes)
		if err != nil {
			t.Fatal(err)
		}
		if f.Type == computer.TypeOp {
			return f
		}
	}
}

func TestFetchComputerFileStopsMidway(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		name := "disconnected"
		if cancelled {
			name = "cancelled"
		}
		t.Run(name, func(t *testing.T) {
			h, dataDir := newPairedHost(t)
			id, state := h.pair(t, "scripted")
			conn := h.dialFilePeer(t, id, state)
			ctx, cancel := context.WithCancel(deadline(t))
			defer cancel()
			type result struct {
				item attachment.Item
				err  error
			}
			done := make(chan result, 1)
			go func() {
				item, err := runtime.FetchComputerFile(ctx, dataDir, id, remoteWorkspace, "a")
				done <- result{item, err}
			}()
			first, _ := scriptedChunks(bytes.Repeat([]byte("x"), computer.FileChunkBytes+5))
			raw, err := json.Marshal(first)
			if err != nil {
				t.Fatal(err)
			}
			op := nextOperation(t, conn)
			if err := conn.Write(computer.Frame{Type: computer.TypeOutcome, ID: op.ID, Status: computer.StatusOK, Result: raw}); err != nil {
				t.Fatal(err)
			}
			nextOperation(t, conn)
			if cancelled {
				cancel()
			} else {
				_ = conn.Close()
				h.awaitConnected(t, id, false)
			}
			got := <-done
			if got.err == nil || got.item.Data() != nil || errors.Is(got.err, context.Canceled) != cancelled {
				t.Errorf("partial read: %d bytes, %v", len(got.item.Data()), got.err)
			}
		})
	}
}
