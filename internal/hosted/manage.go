package hosted

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/remote"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	// manageTimeout bounds one action, and with it how long a revocation
	// can wait for a change being accepted.
	manageTimeout = 10 * time.Second
	// manageTestTimeout allows a definition's longest startup besides.
	manageTestTimeout = manageTimeout + time.Minute
)

// manageFields are the fields each action takes, all of them required.
var manageFields = map[wire.ManageAction][]string{
	wire.ManageDetail:              {"id"},
	wire.ManageCreate:              {"name"},
	wire.ManageRemove:              {"id"},
	wire.ManageRemember:            {"id", "text"},
	wire.ManageSetMemory:           {"id", "memory", "revision"},
	wire.ManageAvatar:              {"id", "avatar"},
	wire.ManageProfile:             {"id"},
	wire.ManageSetProfile:          {"id", "instructions", "skills", "revision"},
	wire.ManageProjects:            {},
	wire.ManageAddProject:          {"id", "project_id"},
	wire.ManageRemoveProject:       {"id", "project_id"},
	wire.ManageAssign:              {"id", "objective"},
	wire.ManageEnd:                 {"id", "responsibility_id"},
	wire.ManageIntegrations:        {},
	wire.ManageAddIntegration:      {"definition"},
	wire.ManageTestIntegration:     {"server"},
	wire.ManageRemoveIntegration:   {"server"},
	wire.ManageAssignIntegration:   {"id", "server"},
	wire.ManageUnassignIntegration: {"id", "server"},
}

// invalidManage says why r is not exactly one known action with its fields,
// or returns "". It never quotes the request.
func invalidManage(r wire.ManageRequest) string {
	takes, known := manageFields[r.Action]
	if !known {
		return "unknown management action"
	}
	given := map[string]bool{
		"id": r.ID != "", "name": r.Name != "", "text": r.Text != "", "memory": r.Memory != nil, "avatar": r.Avatar != nil,
		"instructions": r.Instructions != nil, "skills": r.Skills != nil, "revision": r.Revision != "",
		"project_id": r.ProjectID != "", "objective": r.Objective != "", "responsibility_id": r.ResponsibilityID != "",
		"server": r.Server != "", "definition": r.Definition != nil,
	}
	missing := false
	for _, field := range takes {
		missing = missing || !given[field]
		delete(given, field)
	}
	for _, extra := range given {
		missing = missing || extra
	}
	switch {
	case !missing:
		return ""
	case len(takes) == 0:
		return string(r.Action) + " takes no fields"
	}
	return string(r.Action) + " takes exactly " + strings.Join(takes, ", ")
}

// handleManage performs one management action of a durable host. A paired
// client's change is accepted under the registry, like any command; a server
// test is slow, so it is accepted first and cancelled by a revocation.
func (h *Host) handleManage(w http.ResponseWriter, req *http.Request) {
	var r wire.ManageRequest
	msg := decodeBody(w, req, &r, "management request")
	if msg == "" {
		msg = invalidManage(r)
	}
	if msg != "" {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, msg)
		return
	}
	limit := manageTimeout
	if r.Action == wire.ManageTestIntegration {
		limit = manageTestTimeout
	}
	ctx, cancel := context.WithTimeout(req.Context(), limit)
	defer cancel()
	defer context.AfterFunc(h.base, cancel)() // a stopping host leaves no server behind

	var view any
	var err error
	run := func() { view, err = h.manage(ctx, r) }
	if r.Action.Changes() {
		if !h.accept(w, req, run) {
			return
		}
	} else {
		if !h.accept(w, req, func() {}) {
			return
		}
		run()
	}
	if remote.WriteRefusal(w, context.Cause(req.Context())) {
		return
	}
	if err != nil {
		ref := refusedManage(r.Action, err)
		h.writeError(w, ref.status, ref.code, ref.message)
		return
	}
	h.writeJSON(w, http.StatusOK, view)
}

func (h *Host) manage(ctx context.Context, r wire.ManageRequest) (any, error) {
	rt := h.opts.Runtime
	var err error
	switch r.Action {
	case wire.ManageDetail:
		return rt.ReadAssistantByID(ctx, r.ID)
	case wire.ManageCreate:
		if _, err = rt.CreateAssistant(ctx, r.Name); err == nil {
			return rt.ReadAssistant(ctx, r.Name)
		}
	case wire.ManageRemove:
		_, err = rt.RemoveAssistantByID(ctx, r.ID)
	case wire.ManageRemember:
		err = rt.Remember(ctx, r.ID, r.Text)
	case wire.ManageSetMemory:
		err = rt.SetAssistantMemory(ctx, r.ID, *r.Memory, r.Revision)
	case wire.ManageAvatar:
		err = rt.SetAssistantAvatarJSON(ctx, r.ID, string(r.Avatar))
	case wire.ManageProfile:
		return rt.ReadAssistantProfile(ctx, r.ID)
	case wire.ManageSetProfile:
		p := runtime.AssistantProfile{Instructions: *r.Instructions, Skills: r.Skills, Revision: r.Revision}
		if err = rt.SetAssistantProfile(ctx, r.ID, p); err == nil {
			return rt.ReadAssistantProfile(ctx, r.ID)
		}
	case wire.ManageProjects:
		return rt.ReadProjects(ctx)
	case wire.ManageAddProject:
		_, err = rt.AddProjectAgent(ctx, r.ProjectID, r.ID)
	case wire.ManageRemoveProject:
		_, err = rt.RemoveProjectAgent(ctx, r.ProjectID, r.ID)
	case wire.ManageAssign:
		_, err = rt.Assign(ctx, r.ID, r.Objective)
	case wire.ManageEnd:
		_, err = rt.EndAssistantResponsibility(ctx, r.ID, r.ResponsibilityID)
	default:
		return h.manageIntegrations(ctx, r)
	}
	return struct{}{}, err
}

func (h *Host) manageIntegrations(ctx context.Context, r wire.ManageRequest) (any, error) {
	rt, err := h.opts.Runtime.AssistantIntegrationManager()
	if err != nil {
		return nil, err
	}
	switch r.Action {
	case wire.ManageAddIntegration:
		return rt.AddIntegrationDefinition(ctx, r.Definition)
	case wire.ManageTestIntegration:
		return rt.Integrations(ctx, "test", r.Server, "")
	case wire.ManageRemoveIntegration:
		return rt.Integrations(ctx, "remove", r.Server, "")
	case wire.ManageAssignIntegration:
		return rt.Integrations(ctx, "assign", r.Server, r.ID)
	case wire.ManageUnassignIntegration:
		return rt.Integrations(ctx, "unassign", r.Server, r.ID)
	default:
		return rt.Integrations(ctx, "list", "", "")
	}
}

// manageConflicts are refusals whose text is written for the user.
var manageConflicts = []error{
	runtime.ErrAssistantExists, runtime.ErrAssistantInUse, runtime.ErrAssistantFile, runtime.ErrAssistantFilesLegacy,
	runtime.ErrResponsibilityNotFound, runtime.ErrResponsibilityEnded, runtime.ErrResponsibilityElsewhere,
	runtime.ErrProjectNotFound, runtime.ErrNotProjectAgent, runtime.ErrAlreadyProjectAgent,
}

// refusedManage words a failed action as the local commands do.
func refusedManage(action wire.ManageAction, err error) *refusal {
	conflict := &refusal{status: http.StatusConflict, code: wire.CodeManageRefused, message: err.Error()}
	if input, ok := errors.AsType[*inference.InputError](err); ok {
		return &refusal{status: http.StatusBadRequest, code: wire.CodeInvalidRequest, message: input.Message}
	}
	if errors.Is(err, runtime.ErrAssistantTextInvalid) {
		return &refusal{status: http.StatusBadRequest, code: wire.CodeInvalidRequest, message: err.Error()}
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &refusal{status: http.StatusInternalServerError, code: wire.CodeInternal, message: "the host stopped before the action finished; check what was saved"}
	}
	if errors.Is(err, runtime.ErrAssistantMemoryChanged) {
		conflict.code = wire.CodeMemoryChanged
		return conflict
	}
	if errors.Is(err, runtime.ErrAssistantProfileChanged) {
		conflict.code = wire.CodeProfileChanged
		return conflict
	}
	for _, known := range manageConflicts {
		if errors.Is(err, known) {
			return conflict
		}
	}
	if errors.Is(err, runtime.ErrAssistantNotFound) || errors.Is(err, runtime.ErrAssistantArchived) {
		return refusedAssistant
	}
	if strings.HasSuffix(string(action), "integration") || action == wire.ManageIntegrations {
		return conflict // these errors hold no path or definition
	}
	return &refusal{status: http.StatusInternalServerError, code: wire.CodeInternal, message: "the host could not complete the action"}
}
