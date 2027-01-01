package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

const frameTimeout = 20 * time.Second

func eventsPath(r *http.Request) (string, bool) {
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/runs/")
	if !ok || r.Method != http.MethodGet {
		return "", false
	}
	return strings.CutSuffix(rest, "/events")
}

func (a adapter) events(w http.ResponseWriter, r *http.Request, id string) {
	if !fullID(id) {
		problem(w, http.StatusBadRequest, wire.CodeInvalidRequest, "Enter a full run ID.")
		return
	}
	rc := http.NewResponseController(w)
	if err := errors.Join(rc.SetReadDeadline(time.Time{}), rc.SetWriteDeadline(time.Time{})); err != nil {
		problem(w, http.StatusInternalServerError, wire.CodeInternal, "The stream could not be opened.")
		return
	}
	started := false
	enc := json.NewEncoder(w)
	err := a.client.Observe(r.Context(), id, client.Latest(), func(f wire.Frame) error {
		if !started {
			w.Header().Set("Content-Type", wire.ContentStream)
			started = true
		}
		if err := rc.SetWriteDeadline(time.Now().Add(frameTimeout)); err != nil {
			return err
		}
		if err := enc.Encode(f); err != nil {
			return err
		}
		return rc.Flush()
	})
	if err != nil && !started && r.Context().Err() == nil {
		upstreamError(w, err, false)
	}
}
