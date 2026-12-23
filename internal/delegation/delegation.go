// Package delegation decides whether a parent execution may delegate a brief
// to a child execution now, and at which level (spec 0014).
//
// Delegation does not narrow a child's workspace tools (ADR 0011). This
// package bounds delegation authority and the resources a tree shares.
//
// It is a pure policy: it holds no state, starts nothing and stores nothing.
// The caller supplies the parent's level, the shared tree counts from its
// authoritative store and the current time, and must serialize Admit with
// the commit that records the child, so the counts cannot change in between.
//
// Rejections are errors matching one of the Err* sentinels with errors.Is.
// Their messages are written by this package and never contain the brief, so
// they are safe to return to the model as a tool result.
package delegation

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits shared by a whole delegation tree. Nesting does not reset them.
const (
	MaxActive     = 4       // unfinished descendants at once
	MaxAdmitted   = 8       // descendants admitted over the tree's lifetime
	MaxBriefBytes = 8 << 10 // UTF-8 bytes in one brief
	MaxDepth      = 2       // grandchildren cannot delegate
)

var (
	// ErrInvalid rejects an incomplete or malformed request or root level.
	ErrInvalid = errors.New("invalid delegation request")
	// ErrNotPermitted rejects delegation by, or to, an execution past the
	// nesting boundary or not enabled by its parent.
	ErrNotPermitted = errors.New("delegation is not permitted for this execution")
	// ErrDeadline rejects admission at or after the tree's deadline.
	ErrDeadline = errors.New("the run deadline has passed")
	// ErrLimit rejects admission beyond the tree's shared limits.
	ErrLimit = errors.New("the delegation tree limit is reached")
)

// Role is a delegated execution's authority within its tree.
type Role string

const (
	// Worker cannot delegate.
	Worker Role = "worker"
	// Lead can delegate to workers only.
	Lead Role = "lead"
)

// ChildRole decodes the recorded delegation setting. Roots have no child role.
func ChildRole(allowsDelegation bool) Role {
	if allowsDelegation {
		return Lead
	}
	return Worker
}

// Level is the position of one execution in its delegation tree.
type Level struct {
	Depth       int       // 0 for the root execution
	MayDelegate bool      // whether this execution may admit a child
	Deadline    time.Time // shared by the whole tree
}

// Request is a parent's complete, already parsed delegation call.
type Request struct {
	Brief           string
	AllowDelegation bool // let the child admit one more level
}

// Tree holds the shared counts of the root's delegation tree at admission.
type Tree struct {
	Active   int // admitted descendants not yet terminal
	Admitted int // all descendants admitted so far
}

// Root returns the level of a root execution that must finish by deadline.
// A root may delegate.
func Root(deadline time.Time) (Level, error) {
	if deadline.IsZero() {
		return Level{}, fmt.Errorf("%w: a deadline is required", ErrInvalid)
	}
	return Level{MayDelegate: true, Deadline: deadline}, nil
}

// Admit returns the child's level if parent may delegate req now, given the
// shared tree counts. The child inherits the parent's deadline.
func Admit(parent Level, req Request, tree Tree, now time.Time) (Level, error) {
	if !parent.MayDelegate || parent.Depth >= MaxDepth {
		return Level{}, ErrNotPermitted
	}
	if req.AllowDelegation && parent.Depth+1 >= MaxDepth {
		return Level{}, fmt.Errorf("%w: a grandchild cannot be allowed to delegate", ErrNotPermitted)
	}
	if err := CheckBrief(req.Brief); err != nil {
		return Level{}, err
	}
	if !now.Before(parent.Deadline) {
		return Level{}, ErrDeadline
	}
	if tree.Active >= MaxActive || tree.Admitted >= MaxAdmitted {
		return Level{}, ErrLimit
	}
	return Level{Depth: parent.Depth + 1, MayDelegate: req.AllowDelegation, Deadline: parent.Deadline}, nil
}

// Spend reports whether one more model request may be dispatched by any run
// of a tree that has already recorded requests model requests, under limit
// (zero means unlimited) and the tree's deadline. The
// caller must serialize Spend with the commit that records the request.
func Spend(requests, limit int, deadline, now time.Time) error {
	if !now.Before(deadline) {
		return ErrDeadline
	}
	if limit != 0 && requests >= limit {
		return ErrLimit
	}
	return nil
}

// CheckBrief rejects empty, invalid UTF-8 or oversized delegation briefs.
func CheckBrief(brief string) error {
	switch {
	case strings.TrimSpace(brief) == "":
		return fmt.Errorf("%w: the brief is empty", ErrInvalid)
	case !utf8.ValidString(brief):
		return fmt.Errorf("%w: the brief is not valid UTF-8", ErrInvalid)
	case len(brief) > MaxBriefBytes:
		return fmt.Errorf("%w: the brief exceeds %d bytes", ErrInvalid, MaxBriefBytes)
	}
	return nil
}
