// Package delegation decides whether a parent execution may delegate a brief
// to a child execution now, and at which level (spec 0014).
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

const (
	MaxActive     = 4
	MaxAdmitted   = 8
	MaxBriefBytes = 8 << 10
	MaxDepth      = 2
)

var (
	ErrInvalid      = errors.New("invalid delegation request")
	ErrNotPermitted = errors.New("delegation is not permitted for this execution")
	ErrDeadline     = errors.New("the run deadline has passed")
	ErrLimit        = errors.New("the delegation tree limit is reached")
)

type Role string

const (
	Worker Role = "worker"
	Lead   Role = "lead"
)

func ChildRole(allowsDelegation bool) Role {
	if allowsDelegation {
		return Lead
	}
	return Worker
}

type Level struct {
	Depth       int
	MayDelegate bool
	Deadline    time.Time
}

type Request struct {
	Brief           string
	AllowDelegation bool
}

type Tree struct {
	Active   int
	Admitted int
}

func Root(deadline time.Time) (Level, error) {
	return Level{MayDelegate: true, Deadline: deadline}, nil
}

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
	if !parent.Deadline.IsZero() && !now.Before(parent.Deadline) {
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
	if !deadline.IsZero() && !now.Before(deadline) {
		return ErrDeadline
	}
	if limit != 0 && requests >= limit {
		return ErrLimit
	}
	return nil
}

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
