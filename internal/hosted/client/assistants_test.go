package client

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

// A host from before attachments must not be sent the message without them.
func TestFilesAreNotSentToAHostThatTakesNone(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("the host was sent %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"instance_id":"old","durable":true}`)) // a failed write fails the request
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(path, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	files, err := attachment.Read([]string{path})
	if err != nil {
		t.Fatal(err)
	}
	c := New("")
	c.Base, c.HTTP = srv.URL, srv.Client()
	if _, err = c.SendAssistantChat(t.Context(), "ada", wire.AssistantChatRequest{RequestID: "one", Prompt: "Look"}, files...); !errors.Is(err, ErrNoAttachments) {
		t.Fatalf("send = %v, want ErrNoAttachments", err)
	}
}
