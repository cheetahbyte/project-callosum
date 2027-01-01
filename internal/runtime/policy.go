package runtime

import (
	"time"

	"github.com/cheetahbyte/project-callosum/internal/delegation"
	"github.com/cheetahbyte/project-callosum/internal/history"
)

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

func parentLevel(f history.AdmissionFacts, deadline time.Time) (delegation.Level, error) {
	if f.ParentDepth == 0 {
		return delegation.Root(deadline)
	}
	return delegation.Level{Depth: f.ParentDepth, MayDelegate: f.ParentAllowsDelegation, Deadline: deadline}, nil
}
