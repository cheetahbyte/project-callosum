package delegation_test

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/cheetahbyte/project-callosum/internal/delegation"
	"github.com/cheetahbyte/proof"
)

func ProofSpend(requests, limit int, deadline, now time.Time) {
	proof.Requires(requests >= 0 && limit >= 0)

	err := delegation.Spend(requests, limit, deadline, now)
	expired := !now.Before(deadline)
	hasBudget := limit == 0 || requests < limit

	proof.Assert((err == nil) == (!expired && hasBudget))
	proof.Assert(errors.Is(err, delegation.ErrDeadline) == expired) // deadline wins over limit
	proof.Assert(errors.Is(err, delegation.ErrLimit) == (!expired && !hasBudget))
}

func ProofAdmit(parent delegation.Level, req delegation.Request, tree delegation.Tree, now time.Time) {
	proof.Requires(parent.Depth >= 0)

	child, err := delegation.Admit(parent, req, tree, now)

	proof.Cover(err == nil)

	permitted := parent.MayDelegate && parent.Depth < delegation.MaxDepth &&
		(!req.AllowDelegation || parent.Depth+1 < delegation.MaxDepth)
	validBrief := strings.TrimSpace(req.Brief) != "" && utf8.ValidString(req.Brief) &&
		len(req.Brief) <= delegation.MaxBriefBytes
	inTime := now.Before(parent.Deadline)
	hasRoom := tree.Active < delegation.MaxActive && tree.Admitted < delegation.MaxAdmitted

	switch {
	case !permitted:
		proof.Assert(errors.Is(err, delegation.ErrNotPermitted))
	case !validBrief:
		proof.Assert(errors.Is(err, delegation.ErrInvalid))
	case !inTime:
		proof.Assert(errors.Is(err, delegation.ErrDeadline))
	case !hasRoom:
		proof.Assert(errors.Is(err, delegation.ErrLimit))
	default:
		proof.Assert(err == nil)
		proof.Assert(child.Depth == parent.Depth+1 && child.Depth <= delegation.MaxDepth)
		proof.Assert(child.MayDelegate == req.AllowDelegation)
		proof.Assert(!child.MayDelegate || child.Depth < delegation.MaxDepth)
		proof.Assert(child.Deadline.Equal(parent.Deadline) && now.Before(child.Deadline))
		proof.Assert(delegation.CheckBrief(req.Brief) == nil)
		return
	}

	proof.Assert(child.Depth == 0 && !child.MayDelegate && child.Deadline.IsZero())
}

func ProofRoot(deadline time.Time) {
	root, err := delegation.Root(deadline)

	if deadline.IsZero() {
		proof.Assert(errors.Is(err, delegation.ErrInvalid))
		proof.Assert(root.Depth == 0 && !root.MayDelegate && root.Deadline.IsZero())
		return
	}

	proof.Assert(err == nil)
	proof.Assert(root.Depth == 0)
	proof.Assert(root.MayDelegate)
	proof.Assert(root.Deadline.Equal(deadline))
}

func TestProofs(t *testing.T) { proof.Verify(t) }
