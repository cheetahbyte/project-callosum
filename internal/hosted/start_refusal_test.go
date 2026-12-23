package hosted

import (
	"errors"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/config"
	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestStartRefusalKeepsActionableDetailsOnSocket(t *testing.T) {
	const private = "private-endpoint-token"
	for _, tc := range []struct {
		err    error
		detail string
	}{
		{&runtime.RefusalError{Reason: runtime.RefusedAsk, Err: errors.Join(history.ErrRunWorkspace, errors.New(private))}, "different workspace"},
		{&runtime.RefusalError{Reason: runtime.RefusedAsk, Err: history.ErrRunNotFound}, "no run with that ID"},
		{&runtime.RefusalError{Reason: runtime.RefusedAsk, Err: history.ErrNotActive}, "not active"},
		{&runtime.RefusalError{Reason: runtime.RefusedModel, Err: &config.ModelMismatchError{Saved: "test-model", Chosen: private}}, `bound to model "test-model"`},
		{&runtime.RefusalError{Reason: runtime.RefusedModel, Detail: private}, "remove the model override"},
		{&runtime.RefusalError{Reason: runtime.RefusedContext, Limit: &inference.LimitError{Size: 150, Limit: 100}, Detail: private}, "150 bytes"},
		{&runtime.RefusalError{Reason: runtime.RefusedEffort, Detail: private + "; it supports: off, low"}, "it supports: off, low"},
		{&inference.InputError{Field: "settings", Message: private}, "check config.toml"},
	} {
		ref := refusedStart(tc.err)
		local, paired := ref.startMessage(false), ref.startMessage(true)
		if !strings.Contains(local, tc.detail) || strings.Contains(paired, tc.detail) || strings.Contains(local+paired, private) {
			t.Errorf("%s: local=%q paired=%q", tc.detail, local, paired)
		}
	}
}
