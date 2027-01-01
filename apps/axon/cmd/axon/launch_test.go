package main

import (
	"io"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

func TestParseLaunchModes(t *testing.T) {
	cases := []struct {
		args []string
		want launch
	}{
		{nil, launch{grace: defaultGrace}},
		{[]string{"--callosum", "-c", "--model", "demo/m", "--effort", "high"}, launch{callosum: true, resume: "last", model: "demo/m", effort: "high", grace: defaultGrace}},
		{[]string{"-c"}, launch{resume: "last", grace: defaultGrace}},
		{[]string{"--resume", "abc", "--direct"}, launch{resume: "abc", direct: true, grace: defaultGrace}},
		{[]string{"-c", "--separate-host"}, launch{resume: "last", separate: true, grace: defaultGrace}},
		{[]string{"--headless", "--resume", "abc", "--grace", "5m"}, launch{resume: "abc", headless: true, grace: 5 * time.Minute}},
		{[]string{"--headless", "--stdio", "-c", "--model", "demo/m", "--effort", "high"}, launch{resume: "last", headless: true, stdio: true, model: "demo/m", effort: "high", grace: defaultGrace}},
	}
	for _, c := range cases {
		got, err := parseLaunch(c.args, io.Discard)
		if err != nil {
			t.Errorf("%q: %v", c.args, err)
			continue
		}
		if got.readOnly != nil {
			t.Errorf("%q: read-only set without --ro", c.args)
		}
		if got != c.want {
			t.Errorf("%q = %+v, want %+v", c.args, got, c.want)
		}
	}
	got, err := parseLaunch([]string{"--headless", "--stdio", "--ro=false"}, io.Discard)
	if err != nil || got.readOnly == nil || *got.readOnly {
		t.Errorf("--ro=false = %v, %v; want an explicit false", got.readOnly, err)
	}
	if o := got.options(); o.ReadOnly == nil || *o.ReadOnly {
		t.Errorf("options lost --ro=false: %+v", o)
	}
}

func TestParseLaunchRejectsConflicts(t *testing.T) {
	for _, args := range [][]string{
		{"prompt"},
		{"--callosum", "--direct"}, {"--callosum", "--headless"}, {"--callosum", "--separate-host"}, {"--callosum", "--ro=false"},
		{"-c", "--resume", "abc"},
		{"--headless", "--direct"},
		{"--headless", "--separate-host"},
		{"--direct", "--separate-host"},
		{"--stdio"},
		{"--model", "demo/m"},
		{"--ro"},
		{"--grace", "1m"},
		{"--headless", "--stdio", "--grace", "1m"},
		{"--headless", "--effort", "extreme"},
	} {
		if _, err := parseLaunch(args, io.Discard); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}

// A quit asks first exactly when it would stop work or end the session for
// another client, and the question names what it would stop.
func TestQuitTextNamesWhatAQuitWouldStop(t *testing.T) {
	cases := []struct {
		w     terminalapi.Work
		peers int
		want  string
	}{
		{terminalapi.Work{}, 0, ""},
		{terminalapi.Work{Jobs: 1}, 0, "stops 1 background command"},
		{terminalapi.Work{}, 2, "ends the session for 2 other clients"},
		{terminalapi.Work{Running: true, Agents: 1}, 1, "stops the current run and 1 agent and ends the session for 1 other client"},
	}
	for _, c := range cases {
		if got := quitText(c.w, c.peers); got != c.want {
			t.Errorf("quitText(%+v, %d) = %q, want %q", c.w, c.peers, got, c.want)
		}
	}
}

func TestUseTextNamesWorkAndClients(t *testing.T) {
	if got := useText(terminalapi.Work{Jobs: 2}, 1); got != "2 background commands and 1 other client" {
		t.Errorf("useText = %q", got)
	}
	if got := useText(terminalapi.Work{}, 0); got != "" {
		t.Errorf("useText of nothing = %q", got)
	}
}

// Without a runtime in this process, quitting stops nothing and needs no
// confirmation.
func TestRequestQuitWithoutOwnedRuntimeQuitsAtOnce(t *testing.T) {
	a := attachUI{screen: tui.NewScreen(nil), width: 80, running: true}
	a.requestQuit()
	if !a.quitting || a.quitArmed || a.stopOwned {
		t.Fatalf("quitting %v, armed %v, stop %v; want an immediate quit", a.quitting, a.quitArmed, a.stopOwned)
	}
}

func TestPeerCountExcludesSelf(t *testing.T) {
	clients := []terminalapi.ClientInfo{{ID: "c1"}, {ID: "c2"}, {ID: "c3"}}
	if n := peerCount(clients, "c2"); n != 2 {
		t.Errorf("peerCount = %d, want 2", n)
	}
	if n := peerCount(clients[:1], "c1"); n != 0 {
		t.Errorf("peerCount of self alone = %d, want 0", n)
	}
}

func TestWorkTextNamesEachKind(t *testing.T) {
	cases := map[terminalapi.Work]string{
		{}:                                  "",
		{Running: true}:                     "the current run",
		{Jobs: 1}:                           "1 background command",
		{Running: true, Agents: 2}:          "the current run and 2 agents",
		{Running: true, Jobs: 3, Agents: 1}: "the current run, 3 background commands and 1 agent",
	}
	for w, want := range cases {
		if got := workText(w); got != want {
			t.Errorf("workText(%+v) = %q, want %q", w, got, want)
		}
	}
}
