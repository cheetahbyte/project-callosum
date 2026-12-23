package hosted

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/config"
	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func (r *refusal) startMessage(isRemote bool) string {
	if !isRemote && r.localMessage != "" {
		return r.localMessage
	}
	return r.message
}

// localRefusalMessage names remedies for known refusal reasons. Never format
// arbitrary underlying errors: they can include private paths or credentials.
func localRefusalMessage(r *runtime.RefusalError) string {
	var message string
	switch r.Reason {
	case runtime.RefusedAsk:
		message = "cannot ask during the selected run: " + sideRefusalReason(r.Err)
	case runtime.RefusedFollowUp:
		message = "cannot follow up during the selected run: " + sideRefusalReason(r.Err)
	case runtime.RefusedFollowUpOptions:
		message = "a live conversation takes only a text-only follow-up; remove limits, retention, skills and MCP options, or steer the run"
	case runtime.RefusedModel:
		message = "a side question must use the live run's model; remove the model override"
		if mismatch, ok := errors.AsType[*config.ModelMismatchError](r.Err); ok {
			message = fmt.Sprintf("this interaction is bound to model %q; remove the model override", mismatch.Saved)
		}
	case runtime.RefusedEffort:
		message = "the model does not support the selected reasoning effort or could not verify it" + effortChoices(r.Detail) + "; choose a supported effort or use --effort default"
	case runtime.RefusedEarlierRun:
		var version int
		if _, err := fmt.Sscanf(r.Detail, "record format %d is newer", &version); err != nil || !strings.HasPrefix(r.Detail, fmt.Sprintf("record format %d is newer", version)) {
			return ""
		}
		message = fmt.Sprintf("cannot continue conversation %s: earlier run %s: record format %d is newer than this callosum supports; upgrade callosum", r.Conversation, r.RunID, version)
	case runtime.RefusedHandoffLive:
		message = fmt.Sprintf(`cannot hand off conversation %s: it is working in run %s, which may still change it or receive steering: wait for it to finish, or change its work with: callosum steer %s "message"`, r.HandoffOf, r.RunID, r.RunID)
	case runtime.RefusedHandoff:
		message = handoffStartRefusal(r)
	case runtime.RefusedUnavailable:
		if r.HandoffOf == "" {
			return ""
		}
		message = handoffStartRefusal(r)
	case runtime.RefusedContext:
		if r.Limit == nil {
			return ""
		}
		message = fmt.Sprintf("%s, or raise --max-context-bytes (at most %d)", r.Limit.Error(), inference.MaxContextBytes)
		if r.Conversation != "" {
			message += fmt.Sprintf(`; see what each turn takes with: callosum resume --context %s; or carry its prompts, tool record and latest answer into a new conversation with: callosum handoff %s "prompt"`, r.Conversation, r.Conversation)
		}
		if r.GuidanceBytes > 0 || r.SkillBytes > 0 {
			if r.GuidanceBytes > 0 {
				message = "project_guidance=loaded; " + message
			}
			message += fmt.Sprintf(" (including %d bytes of project guidance and %d bytes of skills)", r.GuidanceBytes, r.SkillBytes)
		}
	default:
		return ""
	}
	return message + "; nothing was sent"
}

func handoffStartRefusal(r *runtime.RefusalError) string {
	prefix := "cannot hand off conversation: "
	if r.HandoffOf != "" {
		prefix = fmt.Sprintf("cannot hand off conversation %s: ", r.HandoffOf)
	}
	if s, limit := r.Handoff, r.Limit; s != nil && limit != nil {
		parts := fmt.Sprintf("earlier prompts and steering %d, earlier context %d, tool record %d, latest answer %d, Callosum labels %d, new prompt %d",
			s.Prompts, s.Context, s.Tools, s.Answer, s.Record-s.Prompts-s.Context-s.Tools-s.Answer, r.PromptBytes)
		if r.GuidanceBytes > 0 {
			parts += fmt.Sprintf(", project guidance %d", r.GuidanceBytes)
		}
		if r.SkillBytes > 0 {
			parts += fmt.Sprintf(", skills %d", r.SkillBytes)
		}
		return fmt.Sprintf("%sthe handoff record and prompt would be %d bytes, over the context limit of %d bytes (%s); a handoff record is never cut: shorten the prompt or raise --max-context-bytes (at most %d)",
			prefix, limit.Size, limit.Limit, parts, inference.MaxContextBytes)
	}
	for _, reason := range []error{history.ErrNotFound, history.ErrAmbiguous, history.ErrMismatch, history.ErrHandoffLive, history.ErrHandoffDelegating, history.ErrUnreadable, history.ErrUnsupported, history.ErrDiverged, history.ErrBusy} {
		if errors.Is(r.Err, reason) {
			message := prefix + reason.Error()
			if r.Settling {
				message += "; wait for it to finish"
			}
			return message
		}
	}
	if r.RunID != "" {
		return prefix + "could not read earlier run " + r.RunID
	}
	return prefix + "the host could not read or use the source conversation"
}

func sideRefusalReason(err error) string {
	switch {
	case errors.Is(err, history.ErrRunWorkspace):
		return "run belongs to a different workspace; use it from its workspace"
	case errors.Is(err, history.ErrMismatch):
		return "saved work has a different endpoint, upstream or model; use the live run's settings"
	case errors.Is(err, runtime.ErrRunNotActive):
		return "run is not active: it finished, was recovered, or its process is gone; send a new turn instead"
	case errors.Is(err, runtime.ErrRunNotFound):
		return "no run with that ID"
	default:
		return "select a live run in this workspace"
	}
}

// effortChoices extracts only known levels from the runtime diagnostic. The
// surrounding text can contain configured target names, so do not forward it.
func effortChoices(detail string) string {
	if strings.HasSuffix(detail, "it supports only off") {
		return "; it supports only off"
	}
	_, listed, ok := strings.Cut(detail, "; it supports: ")
	if !ok || listed == "" {
		return ""
	}
	for _, level := range strings.Split(listed, ", ") {
		if !slices.Contains(inference.Efforts, level) {
			return ""
		}
	}
	return "; it supports: " + listed
}
