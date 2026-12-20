package runtime

import (
	"fmt"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/delegation"
	"github.com/cheetahbyte/project-callosum/internal/history"
)

// This file is the whole of the runtime's legacy grant policy: which tools
// a grant mode holds and what a delegated child may be given. It was moved
// unchanged from the CLI. Agents are to be trusted by default, without
// Callosum grants, so nothing new should build on it; it is kept in one
// place to be removed together with Request.Access and the grant columns
// of the history.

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
	switch mode {
	case "none":
		return []string{}, true
	case "read_only":
		return []string{"list", "read", "find", "grep"}, true
	case "allow_write":
		return []string{"list", "read", "find", "grep", "write", "edit"}, true
	case "allow_native":
		return []string{"list", "read", "find", "grep", "write", "edit", "shell"}, true
	}
	return nil, false
}

// childTools maps the mode a delegate call asks for to tool names.
func childTools(mode string) ([]string, bool) {
	switch mode {
	case "none", "read_only":
		return modeTools(mode)
	}
	return nil, false
}
