package delegation_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/delegation"
)

var (
	now      = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	deadline = now.Add(10 * time.Minute)
	idle     = delegation.Tree{}
)

func root(t *testing.T) delegation.Level {
	t.Helper()
	l, err := delegation.Root(deadline)
	if err != nil {
		t.Fatalf("Root = %v", err)
	}
	return l
}

func admit(t *testing.T, parent delegation.Level, req delegation.Request) delegation.Level {
	t.Helper()
	g, err := delegation.Admit(parent, req, idle, now)
	if err != nil {
		t.Fatalf("Admit(%+v) = %v", req, err)
	}
	return g
}

func TestRootMayDelegateAChildThatCannotDelegateByDefault(t *testing.T) {
	child := admit(t, root(t), delegation.Request{Brief: "check the README against the CLI flags"})

	if child.Depth != 1 || child.MayDelegate || !child.Deadline.Equal(deadline) {
		t.Fatalf("child = %+v, want depth 1, no delegation, parent deadline", child)
	}
	_, err := delegation.Admit(child, delegation.Request{Brief: "nested"}, idle, now)
	if !errors.Is(err, delegation.ErrNotPermitted) {
		t.Fatalf("grandchild of a default child: err = %v, want ErrNotPermitted", err)
	}
}

func TestOnlyAnExplicitlyEnabledChildMaySpawnOneMoreLevel(t *testing.T) {
	child := admit(t, root(t), delegation.Request{Brief: "split the check", AllowDelegation: true})
	if !child.MayDelegate {
		t.Fatalf("child = %+v, want MayDelegate", child)
	}

	grandchild := admit(t, child, delegation.Request{Brief: "check one flag"})
	if grandchild.Depth != 2 || grandchild.MayDelegate {
		t.Fatalf("grandchild = %+v, want depth 2 without delegation", grandchild)
	}
	if _, err := delegation.Admit(grandchild, delegation.Request{Brief: "fourth generation"}, idle, now); !errors.Is(err, delegation.ErrNotPermitted) {
		t.Fatalf("fourth generation: err = %v, want ErrNotPermitted", err)
	}
}

func TestDelegationCannotBePassedToAGrandchild(t *testing.T) {
	child := admit(t, root(t), delegation.Request{Brief: "split", AllowDelegation: true})

	_, err := delegation.Admit(child, delegation.Request{Brief: "pass it on", AllowDelegation: true}, idle, now)
	if !errors.Is(err, delegation.ErrNotPermitted) {
		t.Fatalf("err = %v, want ErrNotPermitted", err)
	}
}

func TestRestoredLevelPastTheBoundaryCannotDelegate(t *testing.T) {
	restored := delegation.Level{Depth: 2, MayDelegate: true, Deadline: deadline}

	if _, err := delegation.Admit(restored, delegation.Request{Brief: "fourth generation"}, idle, now); !errors.Is(err, delegation.ErrNotPermitted) {
		t.Fatalf("err = %v, want ErrNotPermitted", err)
	}
}

func TestIncompleteOrInvalidRequestsAreRejected(t *testing.T) {
	parent := root(t)
	cases := map[string]delegation.Request{
		"empty brief":     {Brief: ""},
		"blank brief":     {Brief: " \n\t"},
		"invalid UTF-8":   {Brief: "check \xff"},
		"oversized brief": {Brief: strings.Repeat("x", delegation.MaxBriefBytes+1)},
	}
	for name, req := range cases {
		if _, err := delegation.Admit(parent, req, idle, now); !errors.Is(err, delegation.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if _, err := delegation.Admit(parent, delegation.Request{Brief: strings.Repeat("x", delegation.MaxBriefBytes)}, idle, now); err != nil {
		t.Errorf("brief at the limit: err = %v", err)
	}
}

func TestDeadlineIsInheritedAndNotReset(t *testing.T) {
	child := admit(t, root(t), delegation.Request{Brief: "split", AllowDelegation: true})
	grandchild := admit(t, child, delegation.Request{Brief: "check"})
	if !grandchild.Deadline.Equal(deadline) {
		t.Fatalf("grandchild deadline = %v, want %v", grandchild.Deadline, deadline)
	}

	for _, at := range []time.Time{deadline, deadline.Add(time.Second)} {
		if _, err := delegation.Admit(child, delegation.Request{Brief: "late"}, idle, at); !errors.Is(err, delegation.ErrDeadline) {
			t.Errorf("admission at %v: err = %v, want ErrDeadline", at, err)
		}
	}
}

func TestRootMayDelegateWithoutDeadline(t *testing.T) {
	unlimited, err := delegation.Root(time.Time{})
	if err != nil || !unlimited.MayDelegate || !unlimited.Deadline.IsZero() {
		t.Fatalf("root: %+v %v", unlimited, err)
	}
	later := now.Add(24 * time.Hour)
	child, err := delegation.Admit(unlimited, delegation.Request{Brief: "check"}, idle, later)
	if err != nil || !child.Deadline.IsZero() {
		t.Fatalf("child: %+v %v", child, err)
	}
	if err = delegation.Spend(100, 0, child.Deadline, later); err != nil {
		t.Fatal(err)
	}
	l := root(t)
	if l.Depth != 0 || !l.MayDelegate || !l.Deadline.Equal(deadline) {
		t.Errorf("root = %+v, want depth 0, may delegate, the given deadline", l)
	}
}

func TestSharedTreeLimitsApplyAcrossNesting(t *testing.T) {
	parent := root(t)
	child := admit(t, parent, delegation.Request{Brief: "split", AllowDelegation: true})
	req := delegation.Request{Brief: "check"}

	if _, err := delegation.Admit(child, req, delegation.Tree{Active: delegation.MaxActive}, now); !errors.Is(err, delegation.ErrLimit) {
		t.Errorf("at the concurrency limit: err = %v, want ErrLimit", err)
	}
	if _, err := delegation.Admit(parent, req, delegation.Tree{Admitted: delegation.MaxAdmitted}, now); !errors.Is(err, delegation.ErrLimit) {
		t.Errorf("at the total limit: err = %v, want ErrLimit", err)
	}
	if _, err := delegation.Admit(child, req, delegation.Tree{Active: delegation.MaxActive - 1, Admitted: delegation.MaxAdmitted - 1}, now); err != nil {
		t.Errorf("below both limits: err = %v", err)
	}
}

func TestRejectionMessagesAreSafeToShowTheModel(t *testing.T) {
	brief := "secret brief text"
	child := admit(t, root(t), delegation.Request{Brief: "split", AllowDelegation: true})
	rejections := map[string]func() error{
		"grandchild allowed to delegate": func() error {
			_, err := delegation.Admit(child, delegation.Request{Brief: brief, AllowDelegation: true}, idle, now)
			return err
		},
		"past the deadline": func() error {
			_, err := delegation.Admit(child, delegation.Request{Brief: brief}, idle, deadline)
			return err
		},
		"tree limit": func() error {
			_, err := delegation.Admit(child, delegation.Request{Brief: brief}, delegation.Tree{Admitted: delegation.MaxAdmitted}, now)
			return err
		},
		"oversized brief": func() error {
			_, err := delegation.Admit(child, delegation.Request{Brief: brief + strings.Repeat("x", delegation.MaxBriefBytes)}, idle, now)
			return err
		},
	}
	for name, reject := range rejections {
		if err := reject(); err == nil || err.Error() == "" || strings.Contains(err.Error(), brief) {
			t.Errorf("%s: err = %v, want a non-empty message without the brief", name, err)
		}
	}
}

func TestTreeSharesOneRequestBudgetAndDeadline(t *testing.T) {
	if err := delegation.Spend(63, 64, deadline, now); err != nil {
		t.Errorf("last request within the budget = %v", err)
	}
	if err := delegation.Spend(64, 64, deadline, now); !errors.Is(err, delegation.ErrLimit) {
		t.Errorf("request beyond the budget = %v, want ErrLimit", err)
	}
	if err := delegation.Spend(10000, 0, deadline, now); err != nil {
		t.Errorf("unlimited request = %v", err)
	}
	if err := delegation.Spend(0, 0, deadline, deadline); !errors.Is(err, delegation.ErrDeadline) {
		t.Errorf("request at the deadline = %v, want ErrDeadline", err)
	}
}
