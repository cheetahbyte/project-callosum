package runtime

import (
	"time"

	"github.com/cheetahbyte/project-callosum/internal/delegation"
	"github.com/cheetahbyte/project-callosum/internal/history"
)

// newPolicy adapts the delegation rules to the facts the history reads in
// its admission and request transactions. They bound nesting depth and the
// resources a tree shares; they never narrow a child's tools, which are
// those of every agent run. Both funcs are pure: they close over the tree's
// original deadline, its shared request limit and a clock, and do no I/O.
func newPolicy(deadline time.Time, now func() time.Time, treeRequests int) *history.Policy {
	return &history.Policy{
		Admit: func(f history.AdmissionFacts) error {
			parent, err := parentLevel(f, deadline)
			if err != nil {
				return err
			}
			_, err = delegation.Admit(parent,
				delegation.Request{Brief: f.Brief, AllowDelegation: f.AllowDelegation},
				delegation.Tree{Active: f.TreeActive, Admitted: f.TreeChildren}, now())
			return err
		},
		Spend: func(f history.SpendFacts) error {
			return delegation.Spend(f.TreeRequests, treeRequests, deadline, now())
		},
	}
}

// parentLevel is the delegation level of the parent the facts describe.
func parentLevel(f history.AdmissionFacts, deadline time.Time) (delegation.Level, error) {
	if f.ParentDepth == 0 {
		return delegation.Root(deadline)
	}
	return delegation.Level{Depth: f.ParentDepth, MayDelegate: f.ParentAllowsDelegation, Deadline: deadline}, nil
}
