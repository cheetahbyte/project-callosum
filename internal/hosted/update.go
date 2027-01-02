package hosted

import (
	"net/http"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

func (h *Host) hostInfo() wire.HostInfo {
	h.mu.Lock()
	info := h.info
	info.UpdatePending = h.updatePending
	info.ManualRestart = h.access != nil || h.registry.Load() != nil
	checker := h.opts.UpdateChecker
	h.mu.Unlock()
	if checker != nil {
		st := checker.Cached()
		info.LatestVersion = st.LatestVersion
		info.ReleaseURL = st.ReleaseURL
		info.UpdateAvailable = st.UpdateAvailable
	}
	return info
}

func (h *Host) PrepareUpdate(replaced bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.updatePending = replaced
	if !replaced || h.shutting || h.access != nil || h.registry.Load() != nil || h.working != 0 {
		return false
	}
	if h.jobs != nil && len(h.jobs.Owned()) != 0 || h.soma != nil && h.soma.Busy() {
		return false
	}
	h.shutting = true
	return true
}

func (h *Host) RequestRestart() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.shutting || h.working != 0 || h.active != 0 {
		return false
	}
	if h.jobs != nil && len(h.jobs.Owned()) != 0 || h.soma != nil && h.soma.Busy() {
		return false
	}
	h.shutting = true
	return true
}

func (h *Host) beginWork() func() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.shutting {
		return nil
	}
	h.working++
	return h.endWork
}

func (h *Host) endWork() {
	h.mu.Lock()
	h.working--
	h.mu.Unlock()
}

func (h *Host) backgroundWork(task func()) {
	if done := h.beginWork(); done != nil {
		h.wg.Go(func() {
			defer done()
			task()
		})
	}
}

func (h *Host) guardUpdates(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.URL.Path != "/v1/restart" {
			done := h.beginWork()
			if done == nil {
				h.writeError(w, http.StatusServiceUnavailable, wire.CodeShuttingDown, "the host is shutting down")
				return
			}
			defer done()
		}
		next.ServeHTTP(w, r)
	})
}
