//go:build darwin || linux

package hosted

import (
	"net/http"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestAgentTurnRouteRejectsMissingInput(t *testing.T) {
	h := newHarness(t, Options{Runtime: runtime.New(runtime.Options{DataDir: t.TempDir(), Workspace: t.TempDir()})})
	resp, err := h.client.Do(h.request(http.MethodPost, "/v1/project-agent-turns", []byte(`{}`)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid agent turn = %s, want 400", resp.Status)
	}
}
