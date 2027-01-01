//go:build darwin || linux

package mcp

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/mcp/mcptest"
)

func probe(t *testing.T, def Definition) ProbeResult {
	t.Helper()
	before := time.Now()
	r, err := Probe(t.Context(), def)
	if err != nil {
		t.Fatal(err)
	}
	if r.CheckedAt.Before(before.Add(-time.Second)) || (r.Status == ProbeOK) != (r.Tools != nil) {
		t.Errorf("probe = %+v", r)
	}
	return r
}

func TestProbeListsToolsWithoutCallingOne(t *testing.T) {
	for _, tc := range []struct {
		mode       string
		tools      int
		incomplete bool
	}{{mcptest.ModeDefault, len(mcptest.Tools), false}, {mcptest.ModeCatalog, mcptest.CatalogSize, false}, {mcptest.ModeManyTools, maxTools, true}} {
		def, log := fake(t, tc.mode)
		r := probe(t, def)
		if r.Status != ProbeOK || len(r.Tools) != tc.tools || r.Incomplete != tc.incomplete {
			t.Errorf("%s: %s, %d tools, incomplete %t", tc.mode, r.Status, len(r.Tools), r.Incomplete)
		}
		if lines := logLines(t, log); count(lines, "start pid=") != 1 || count(lines, "call:") != 0 {
			t.Errorf("%s: log = %q", tc.mode, lines)
		}
		assertGone(t, pid(t, log))
	}
}

func TestProbeTellsHTTPFailuresApart(t *testing.T) {
	status := func(code int) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
	}
	for name, tc := range map[string]struct {
		answer func(http.ResponseWriter, *http.Request)
		bare   bool
		want   ProbeStatus
	}{
		"header refused":       {status(http.StatusUnauthorized), false, ProbeHeaderRejected},
		"header forbidden":     {status(http.StatusForbidden), false, ProbeHeaderRejected},
		"no credential":        {status(http.StatusUnauthorized), true, ProbeLoginRequired},
		"forbidden to anyone":  {status(http.StatusForbidden), true, ProbeFailed},
		"broken":               {status(http.StatusBadGateway), false, ProbeFailed},
		"silent until timeout": {func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, false, ProbeTimedOut},
	} {
		t.Run(name, func(t *testing.T) {
			s := serveRemote(t, func(w http.ResponseWriter, r *http.Request, _ string, _ json.RawMessage) bool {
				tc.answer(w, r)
				return true
			})
			def := definitionFor(t, s.URL)
			def.StartTimeout = time.Second
			if tc.bare {
				def.Headers = http.Header{}
			}
			r := probe(t, def)
			if r.Status != tc.want || r.Reason == "" {
				t.Fatalf("probe = %+v, want %s", r, tc.want)
			}
			safe(t, Report{Message: r.Reason}, s.URL)
		})
	}
}

func TestProbeTellsProgramFailuresApart(t *testing.T) {
	slow, _ := fake(t, mcptest.ModeSlowStart)
	slow.StartTimeout = time.Second
	old, _ := fake(t, mcptest.ModeBadVersion)
	for want, def := range map[ProbeStatus]Definition{
		ProbeTimedOut: slow, ProbeFailed: old, ProbeUnusable: {Name: "bad", Unavailable: "its transport is not supported"},
	} {
		if r := probe(t, def); r.Status != want || r.Reason == "" {
			t.Errorf("probe = %+v, want %s", r, want)
		}
	}
}

func TestProbeOfAnAxonServerFollowsItsSignIn(t *testing.T) {
	f := newSignInFixture(t)
	check := func(want ProbeStatus) {
		t.Helper()
		defs, _ := f.load(t)
		r := probe(t, defs["remote"])
		if r.Status != want || strings.Contains(r.Reason, "access-") || strings.Contains(r.Reason, "refresh-") {
			t.Errorf("probe = %+v, want %s", r, want)
		}
		if want == ProbeOK && !slices.Contains(r.Tools, "echo") {
			t.Errorf("tools = %q", r.Tools)
		}
	}
	check(ProbeLoginRequired)
	f.store(t, f.server.URL, "access-1", time.Now().Add(time.Hour))
	check(ProbeOK)
	f.refuse = true
	f.store(t, f.server.URL, "access-0", time.Now().Add(time.Hour))
	check(ProbeLoginRequired)
}
