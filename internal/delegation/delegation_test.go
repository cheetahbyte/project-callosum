package delegation_test

import (
	"errors"
	"slices"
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

func root(t *testing.T, tools ...string) delegation.Grant {
	t.Helper()
	g, err := delegation.Root(tools, deadline)
	if err != nil {
		t.Fatalf("Root(%v) = %v", tools, err)
	}
	return g
}

func admit(t *testing.T, parent delegation.Grant, req delegation.Request) delegation.Grant {
	t.Helper()
	g, err := delegation.Admit(parent, req, idle, now)
	if err != nil {
		t.Fatalf("Admit(%+v) = %v", req, err)
	}
	return g
}

func TestRootMayDelegateAChildThatCannotDelegateByDefault(t *testing.T) {
	child := admit(t, root(t, "list", "read"), delegation.Request{Brief: "check the README against the CLI flags"})

	if child.Depth != 1 || child.MayDelegate || len(child.Tools) != 0 || !child.Deadline.Equal(deadline) {
		t.Fatalf("child = %+v, want depth 1, no delegation, no tools, parent deadline", child)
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

func TestRestoredGrantPastTheBoundaryCannotDelegate(t *testing.T) {
	restored := delegation.Grant{Depth: 2, MayDelegate: true, Deadline: deadline}

	if _, err := delegation.Admit(restored, delegation.Request{Brief: "fourth generation"}, idle, now); !errors.Is(err, delegation.ErrNotPermitted) {
		t.Fatalf("err = %v, want ErrNotPermitted", err)
	}
}

func TestChildToolsAreARequestedSubsetOfTheParentsListAndReadAccess(t *testing.T) {
	parent := root(t, "shell", "edit", "write", "read", "list")

	child := admit(t, parent, delegation.Request{Brief: "inspect", Tools: []string{"read", "list"}})
	if !slices.Equal(child.Tools, []string{"list", "read"}) {
		t.Fatalf("child tools = %v, want [list read]", child.Tools)
	}
	readOnly := admit(t, parent, delegation.Request{Brief: "inspect", Tools: []string{"read"}})
	if !slices.Equal(readOnly.Tools, []string{"read"}) {
		t.Fatalf("child tools = %v, want [read]", readOnly.Tools)
	}
}

func TestChildCannotReceiveWriteEditOrShell(t *testing.T) {
	parent := root(t, "list", "read", "write", "edit", "shell")
	for _, tool := range []string{"write", "edit", "shell"} {
		_, err := delegation.Admit(parent, delegation.Request{Brief: "fix it", Tools: []string{"read", tool}}, idle, now)
		if !errors.Is(err, delegation.ErrAuthority) {
			t.Errorf("%s: err = %v, want ErrAuthority", tool, err)
		}
	}
}

func TestDescendantCannotRecoverAccessAnAncestorDropped(t *testing.T) {
	parent := root(t, "list", "read")
	child := admit(t, parent, delegation.Request{Brief: "list only", Tools: []string{"list"}, AllowDelegation: true})

	_, err := delegation.Admit(child, delegation.Request{Brief: "read again", Tools: []string{"read"}}, idle, now)
	if !errors.Is(err, delegation.ErrAuthority) {
		t.Fatalf("grandchild regaining read: err = %v, want ErrAuthority", err)
	}
	if _, err := delegation.Admit(root(t, "list"), delegation.Request{Brief: "read", Tools: []string{"read"}}, idle, now); !errors.Is(err, delegation.ErrAuthority) {
		t.Fatalf("child gaining read the root lacks: err = %v, want ErrAuthority", err)
	}
}

func TestChildGrantDoesNotAliasTheRequest(t *testing.T) {
	tools := []string{"read"}
	child := admit(t, root(t, "list", "read"), delegation.Request{Brief: "inspect", Tools: tools})
	tools[0] = "list"
	if !slices.Equal(child.Tools, []string{"read"}) {
		t.Fatalf("child tools changed with the request slice: %v", child.Tools)
	}
}

func TestIncompleteOrInvalidRequestsAreRejected(t *testing.T) {
	parent := root(t, "list", "read")
	cases := map[string]delegation.Request{
		"empty brief":     {Brief: ""},
		"blank brief":     {Brief: " \n\t"},
		"invalid UTF-8":   {Brief: "check \xff"},
		"oversized brief": {Brief: strings.Repeat("x", delegation.MaxBriefBytes+1)},
		"unknown tool":    {Brief: "inspect", Tools: []string{"fetch"}},
		"duplicate tool":  {Brief: "inspect", Tools: []string{"read", "read"}},
		"empty tool name": {Brief: "inspect", Tools: []string{""}},
		"later duplicate": {Brief: "inspect", Tools: []string{"list", "read", "list"}},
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

func TestRootRequiresADeadlineAndKnownTools(t *testing.T) {
	if _, err := delegation.Root(nil, time.Time{}); !errors.Is(err, delegation.ErrInvalid) {
		t.Errorf("zero deadline: err = %v, want ErrInvalid", err)
	}
	if _, err := delegation.Root([]string{"read", "fetch"}, deadline); !errors.Is(err, delegation.ErrInvalid) {
		t.Errorf("unknown tool: err = %v, want ErrInvalid", err)
	}
	g := root(t, "read", "list")
	if g.Depth != 0 || !g.MayDelegate || !slices.Equal(g.Tools, []string{"list", "read"}) {
		t.Errorf("root = %+v, want depth 0, may delegate, tools [list read]", g)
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
	_, err := delegation.Admit(root(t, "list"), delegation.Request{Brief: brief, Tools: []string{"read"}}, idle, now)
	if err == nil || err.Error() == "" || strings.Contains(err.Error(), brief) {
		t.Fatalf("err = %v, want a non-empty message without the brief", err)
	}
}

func TestTreeSharesOneRequestBudgetAndDeadline(t *testing.T) {
	if err := delegation.Spend(delegation.MaxRequests-1, delegation.MaxRequests, deadline, now); err != nil {
		t.Errorf("last request within the budget = %v", err)
	}
	if err := delegation.Spend(delegation.MaxRequests, delegation.MaxRequests, deadline, now); !errors.Is(err, delegation.ErrLimit) {
		t.Errorf("request beyond the budget = %v, want ErrLimit", err)
	}
	if err := delegation.Spend(0, delegation.MaxRequests, deadline, deadline); !errors.Is(err, delegation.ErrDeadline) {
		t.Errorf("request at the deadline = %v, want ErrDeadline", err)
	}
}
