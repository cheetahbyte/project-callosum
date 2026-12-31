package hosted

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// handleOperations reads a page of a run's tool operations. The order of the
// reads matters: the run's status comes before the page, so that an operation
// it shows unfinished in an ended run really has no result, and the finishes
// come after it, because the run reports a finish before it saves it.
func (h *Host) handleOperations(w http.ResponseWriter, req *http.Request) {
	after, limit, ok := pageOf(req.URL.Query(), "after")
	if !ok {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, badPage)
		return
	}
	r, ref := h.find(req.Context(), req.PathValue("id"))
	if ref != nil {
		h.writeError(w, ref.status, ref.code, ref.message)
		return
	}
	s := r.snapshot()
	out := wire.OperationsResponse{Operations: []wire.ToolOperation{}}
	if h.opts.Runtime != nil {
		rows, more, err := h.opts.Runtime.ReadOperationsPage(req.Context(), s.RunID, after, limit)
		if err != nil {
			h.writeError(w, http.StatusInternalServerError, wire.CodeInternal, "the host could not read the run's tool operations")
			return
		}
		finished := r.recentFinishes()
		for _, row := range rows {
			op := pagedOperation(row, s.Status == wire.StatusEnded)
			if tool, seen := finished[op.OperationID]; seen {
				op.Tool = tool
			}
			out.Operations = append(out.Operations, op)
		}
		if more {
			out.Next = rows[len(rows)-1].Seq
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	h.writeJSON(w, http.StatusOK, out)
}

const badPage = "a page takes a position of at least 0 and a limit from 1 to 500"

// pageOf reads the position named key, default 0, and the limit of a page.
func pageOf(q url.Values, key string) (position int64, limit int, ok bool) {
	limit = wire.DefaultPage
	var err error
	if q.Has(key) {
		if position, err = strconv.ParseInt(q.Get(key), 10, 64); err != nil || position < 0 {
			return 0, 0, false
		}
	}
	if q.Has("limit") {
		if limit, err = strconv.Atoi(q.Get("limit")); err != nil || limit < 1 || limit > wire.MaxPage {
			return 0, 0, false
		}
	}
	return position, limit, true
}

func pagedOperation(o runtime.PagedOperation, ended bool) wire.ToolOperation {
	op := wire.ToolOperation{
		Tool: wire.Tool{
			OperationID: o.ID, ParentID: o.Parent, RequestID: o.RequestID, Name: o.Tool,
			Phase: string(inference.ToolStarted), Outcome: o.Outcome,
			ChangedPath: o.ChangedPath, ShellStatus: o.ShellStatus, ExitCode: o.ExitCode,
		},
		Seq: o.Seq, StartedAt: o.StartedAt.UTC(),
	}
	switch {
	case !o.SettledAt.IsZero():
		op.Phase, op.Effect = string(inference.ToolFinished), o.Effect
		op.ElapsedMS = o.SettledAt.Sub(o.StartedAt).Milliseconds()
	case ended:
		op.Phase, op.Effect = wire.PhaseUnsettled, o.Effect
	}
	return op
}

// recentFinishes returns the latest operations r reported finished, by ID.
func (r *run) recentFinishes() map[string]wire.Tool {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]wire.Tool, len(r.log.finishes))
	for _, t := range r.log.finishes {
		out[t.OperationID] = t
	}
	return out
}
