package runtime

import (
	"fmt"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/delegation"
	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// newPolicy adapts the delegation rules to the facts the history reads in
// its admission and request transactions. Both funcs are pure: they close
// over the tree's original deadline, its shared request limit and a clock,
// and do no I/O.
func newPolicy(deadline time.Time, now func() time.Time, treeRequests int) *history.Policy {
	return &history.Policy{
		Admit: func(f history.AdmissionFacts) error {
			parent, err := parentGrant(f, deadline)
			if err != nil {
				return err
			}
			tools, ok := childTools(f.Mode)
			if !ok {
				return fmt.Errorf("%w: unknown child tools", delegation.ErrInvalid)
			}
			_, err = delegation.Admit(parent,
				delegation.Request{Brief: f.Brief, Tools: tools, AllowDelegation: f.AllowDelegation},
				delegation.Tree{Active: f.TreeActive, Admitted: f.TreeChildren}, now())
			return err
		},
		Spend: func(f history.SpendFacts) error {
			return delegation.Spend(f.TreeRequests, treeRequests, deadline, now())
		},
	}
}

// parentGrant is the delegation grant of the parent the facts describe.
func parentGrant(f history.AdmissionFacts, deadline time.Time) (delegation.Grant, error) {
	tools, ok := modeTools(f.ParentMode)
	if !ok {
		return delegation.Grant{}, fmt.Errorf("%w: unknown parent grant", delegation.ErrInvalid)
	}
	if f.ParentDepth == 0 {
		return delegation.Root(tools, deadline)
	}
	return delegation.Grant{Depth: f.ParentDepth, Tools: tools, MayDelegate: f.ParentAllowsDelegation, Deadline: deadline}, nil
}

// modeTools maps a grant mode to the tool names it holds.
func modeTools(mode string) ([]string, bool) {
	return inference.Access(mode).ToolNames()
}

// childTools maps the mode a delegate call asks for to tool names.
func childTools(mode string) ([]string, bool) {
	if !inference.Access(mode).Delegable() {
		return nil, false
	}
	return modeTools(mode)
}
