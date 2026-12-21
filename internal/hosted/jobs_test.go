//go:build darwin || linux

package hosted

import (
	"bytes"
	"io"
	"net/http"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestDurableSocketExposesJobStatus(t *testing.T) {
	h := newHarness(t, Options{Runtime: runtime.New(runtime.Options{DataDir: t.TempDir(), Workspace: t.TempDir()})})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://callosum/v1/jobs/00112233", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNotFound || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("job status response: %s %v", resp.Status, resp.Header)
	}
	check, err := io.ReadAll(resp.Body)
	if err != nil || !bytes.Contains(check, []byte(`"unknown_job"`)) {
		t.Fatalf("job status body = %s, %v", check, err)
	}
}

func TestDurableSocketListsEmptyCheckout(t *testing.T) {
	h := newHarness(t, Options{Runtime: runtime.New(runtime.Options{DataDir: t.TempDir(), Workspace: t.TempDir()})})
	resp, err := h.client.Do(h.request(http.MethodGet, "/v1/jobs", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || string(bytes.TrimSpace(body)) != `{"jobs":[],"truncated":false}` {
		t.Fatalf("list = %s: %s (%v)", resp.Status, body, err)
	}
}
