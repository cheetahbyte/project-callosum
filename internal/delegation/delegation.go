// Package delegation decides whether a parent execution may delegate a brief
// to a child execution, and with which grant (spec 0014).
//
// It is a pure policy: it holds no state, starts nothing and stores nothing.
// The caller supplies the parent's grant, the shared tree counts from its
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
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits shared by a whole delegation tree. Nesting does not reset them.
const (
	MaxActive     = 4       // unfinished descendants at once
	MaxAdmitted   = 8       // descendants admitted over the tree's lifetime
	MaxBriefBytes = 8 << 10 // UTF-8 bytes in one brief
	MaxRequests   = 32      // model requests of all runs in the tree, the root included
	maxDepth      = 2       // grandchildren cannot delegate
)

// knownTools are the tool names a root grant may hold.
var knownTools = []string{"edit", "find", "grep", "list", "read", "shell", "write"}

// delegable are the tools a child may receive, if its parent holds them.
var delegable = []string{"find", "grep", "list", "read"}

var (
	// ErrInvalid rejects an incomplete or malformed request or root grant.
	ErrInvalid = errors.New("invalid delegation request")
	// ErrNotPermitted rejects delegation by, or to, an execution past the
	// nesting boundary or not enabled by its parent.
	ErrNotPermitted = errors.New("delegation is not permitted for this execution")
	// ErrAuthority rejects tools the parent lacks or a child may never hold.
	ErrAuthority = errors.New("requested tools exceed the delegable authority")
	// ErrDeadline rejects admission at or after the tree's deadline.
	ErrDeadline = errors.New("the run deadline has passed")
	// ErrLimit rejects admission beyond the tree's shared limits.
	ErrLimit = errors.New("the delegation tree limit is reached")
)

// Grant is the effective delegation authority of one execution.
type Grant struct {
	Depth       int       // 0 for the root execution
	Tools       []string  // effective tool names, sorted, no duplicates
	MayDelegate bool      // whether this execution may admit a child
	Deadline    time.Time // shared by the whole tree
}

// Request is a parent's complete, already parsed delegation call.
type Request struct {
	Brief           string
	Tools           []string // requested subset of the parent's read-only tools
	AllowDelegation bool     // let the child admit one more level
}

// Tree holds the shared counts of the root's delegation tree at admission.
type Tree struct {
	Active   int // admitted descendants not yet terminal
	Admitted int // all descendants admitted so far
}

// Root returns the grant of a root execution that holds tools under its
// existing authority and must finish by deadline. A root may delegate.
func Root(tools []string, deadline time.Time) (Grant, error) {
	if deadline.IsZero() {
		return Grant{}, fmt.Errorf("%w: a deadline is required", ErrInvalid)
	}
	set, err := toolSet(tools, knownTools)
	if err != nil {
		return Grant{}, err
	}
	return Grant{Tools: set, MayDelegate: true, Deadline: deadline}, nil
}

// Admit returns the child's grant if parent may delegate req now, given the
// shared tree counts. The child inherits the parent's deadline and holds only
// the requested tools.
func Admit(parent Grant, req Request, tree Tree, now time.Time) (Grant, error) {
	if !parent.MayDelegate || parent.Depth >= maxDepth {
		return Grant{}, ErrNotPermitted
	}
	if req.AllowDelegation && parent.Depth+1 >= maxDepth {
		return Grant{}, fmt.Errorf("%w: a grandchild cannot be allowed to delegate", ErrNotPermitted)
	}
	if err := checkBrief(req.Brief); err != nil {
		return Grant{}, err
	}
	tools, err := toolSet(req.Tools, knownTools)
	if err != nil {
		return Grant{}, err
	}
	for _, t := range tools {
		if !slices.Contains(delegable, t) || !slices.Contains(parent.Tools, t) {
			return Grant{}, fmt.Errorf("%w: %s", ErrAuthority, t)
		}
	}
	if !now.Before(parent.Deadline) {
		return Grant{}, ErrDeadline
	}
	if tree.Active >= MaxActive || tree.Admitted >= MaxAdmitted {
		return Grant{}, ErrLimit
	}
	return Grant{Depth: parent.Depth + 1, Tools: tools, MayDelegate: req.AllowDelegation, Deadline: parent.Deadline}, nil
}

// Spend reports whether one more model request may be dispatched by any run
// of a tree that has already recorded requests model requests, under limit
// (MaxRequests unless the caller narrows it) and the tree's deadline. The
// caller must serialize Spend with the commit that records the request.
func Spend(requests, limit int, deadline, now time.Time) error {
	if !now.Before(deadline) {
		return ErrDeadline
	}
	if requests >= limit {
		return ErrLimit
	}
	return nil
}

func checkBrief(brief string) error {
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

// toolSet returns a sorted copy of names, each of which must be in known and
// appear once.
func toolSet(names, known []string) ([]string, error) {
	set := make([]string, 0, len(names))
	for _, n := range names {
		if !slices.Contains(known, n) {
			return nil, fmt.Errorf("%w: unknown tool %.32q", ErrInvalid, n)
		}
		if slices.Contains(set, n) {
			return nil, fmt.Errorf("%w: duplicate tool %q", ErrInvalid, n)
		}
		set = append(set, n)
	}
	slices.Sort(set)
	return set, nil
}
