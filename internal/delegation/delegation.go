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
	if deadline.IsZero() {
		return Level{}, fmt.Errorf("%w: a deadline is required", ErrInvalid)
	}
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
	if !now.Before(parent.Deadline) {
		return Level{}, ErrDeadline
	}
	if tree.Active >= MaxActive || tree.Admitted >= MaxAdmitted {
		return Level{}, ErrLimit
	}
	return Level{Depth: parent.Depth + 1, MayDelegate: req.AllowDelegation, Deadline: parent.Deadline}, nil
}

func Spend(requests, limit int, deadline, now time.Time) error {
	if !now.Before(deadline) {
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
