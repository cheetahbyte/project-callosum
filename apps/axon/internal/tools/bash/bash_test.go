package bash

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
)

var _ core.Observer = (*recorder)(nil)

type recorder struct {
	mu       sync.Mutex
	entries  []string
	launches []core.Launch
	signal   chan struct{}
}

func (r *recorder) add(s string) {
	r.mu.Lock()
	r.entries = append(r.entries, s)
	r.mu.Unlock()
	if r.signal != nil {
		select {
		case r.signal <- struct{}{}:
		default:
		}
	}
}
func (r *recorder) Launched(l core.Launch) func(core.Outcome) {
	r.mu.Lock()
	r.launches = append(r.launches, l)
	r.entries = append(r.entries, fmt.Sprintf("launch %s %s %s", l.Command, l.Origin, l.Prefix))
	r.mu.Unlock()
	return func(o core.Outcome) { r.add(fmt.Sprintf("settle %s %s", l.Command, o.String())) }
}
func (r *recorder) Changed(path string) { r.add("changed " + path) }
func (r *recorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.entries...)
}

func TestBashObservesLaunchAndSettlement(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	for _, nested := range []bool{false, true} {
		rec := &recorder{}
		dir := t.TempDir()
		ctx := context.Background()
		origin := "main"
		if nested {
			ctx = core.WithParent(ctx, "call1")
			origin = "script"
		}
		(tool{}).Run(ctx, core.ToolEnv{Cwd: dir, Observe: rec}, []byte(`{"command":"  exit 3  "}`))
		want := []string{"launch exit 3 " + origin + " ", "settle exit 3 exit 3"}
		if got := rec.snapshot(); !reflect.DeepEqual(got, want) {
			t.Fatalf("got %q want %q", got, want)
		}
		if len(rec.launches) != 1 || rec.launches[0].Dir != dir {
			t.Fatalf("launches = %+v", rec.launches)
		}
	}
}
func TestUnstartedCallObservesNothing(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	dir := t.TempDir()
	for _, tc := range []struct{ dir, raw string }{{filepath.Join(dir, "missing"), `{"command":"true"}`}, {dir, `{"timeout":-1,"command":"true"}`}} {
		rec := &recorder{}
		(tool{}).Run(context.Background(), core.ToolEnv{Cwd: tc.dir, Observe: rec}, []byte(tc.raw))
		if got := rec.snapshot(); len(got) != 0 {
			t.Fatalf("got %q", got)
		}
	}
}
func TestLaunchCarriesAppliedPrefix(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	for _, skip := range []bool{false, true} {
		rec := &recorder{}
		settings := core.BashSettings{Prefix: "env"}
		prefix := "env"
		if skip {
			settings.PrefixSkip = []string{"exit"}
			prefix = ""
		}
		(tool{}).Run(context.Background(), core.ToolEnv{Cwd: t.TempDir(), Observe: rec, Bash: settings}, []byte(`{"command":"exit 3"}`))
		want := []string{"launch exit 3 main " + prefix, "settle exit 3 exit 3"}
		if got := rec.snapshot(); !reflect.DeepEqual(got, want) {
			t.Fatalf("got %q want %q", got, want)
		}
	}
}

func TestSettleKinds(t *testing.T) {
	if got := Settle(nil, false, false); got != (core.Outcome{Kind: "unknown"}) {
		t.Errorf("unknown = %+v", got)
	}
	if got := Settle(nil, true, false).Kind; got != "timeout" {
		t.Errorf("timeout = %s", got)
	}
	if got := Settle(nil, false, true).Kind; got != "cancelled" {
		t.Errorf("cancelled = %s", got)
	}
	if got := (core.Outcome{Kind: "exit", Code: 3}).String(); got != "exit 3" {
		t.Errorf("string = %s", got)
	}
}

func ptr(f float64) *float64 { return &f }

func TestParseCallTimeout(t *testing.T) {
	cases := []struct {
		raw     string
		want    float64
		wantErr string
	}{
		{`{"command":"ls"}`, 120, ""},
		{`{"command":"ls","timeout":0}`, 0, ""},
		{`{"command":"ls","timeout":2.5}`, 2.5, ""},
		{`{"command":"ls","timeout":600}`, 600, ""},
		{`{"command":"ls","timeout":601}`, 0, "maximum is 600"},
		{`{"command":"ls","timeout":-1}`, 0, "invalid timeout"},
	}
	for _, c := range cases {
		got, err := parseCall([]byte(c.raw), core.BashSettings{})
		if c.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("%s: error = %v, want %q", c.raw, err, c.wantErr)
			}
			continue
		}
		if err != nil || got.timeout != c.want {
			t.Errorf("%s: timeout = %v, %v; want %v", c.raw, got.timeout, err, c.want)
		}
	}
}

func TestParseCallBackgroundAfter(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		setting *float64
		want    float64
		wantErr bool
	}{
		{"default", `{"command":"ls"}`, nil, 30, false},
		{"setting", `{"command":"ls"}`, ptr(5), 5, false},
		{"setting zero disables", `{"command":"ls"}`, ptr(0), 0, false},
		{"negative setting falls back", `{"command":"ls"}`, ptr(-3), 30, false},
		{"infinite setting falls back", `{"command":"ls"}`, ptr(math.Inf(1)), 30, false},
		{"override", `{"command":"ls","to_background_after":2}`, ptr(5), 2, false},
		{"override zero", `{"command":"ls","to_background_after":0}`, nil, 0, false},
		{"negative override", `{"command":"ls","to_background_after":-1}`, nil, 0, true},
	}
	for _, c := range cases {
		got, err := parseCall([]byte(c.raw), core.BashSettings{BackgroundAfter: c.setting})
		if c.wantErr {
			if err == nil {
				t.Errorf("%s: no error", c.name)
			}
			continue
		}
		if err != nil || got.after != c.want {
			t.Errorf("%s: after = %v, %v; want %v", c.name, got.after, err, c.want)
		}
	}
}

func TestParseCallBackgroundArgs(t *testing.T) {
	got, err := parseCall([]byte(`{"command":"npm run dev","description":"dev server","run_in_background":true}`), core.BashSettings{})
	if err != nil || !got.background || got.description != "dev server" || got.command != "npm run dev" {
		t.Fatalf("call = %+v, %v", got, err)
	}
}

func TestSpecGuidesInteractiveBackgroundVerification(t *testing.T) {
	description := (tool{}).Spec().Description
	for _, want := range []string{
		"In interactive sessions, start long test suites, builds, and checks with run_in_background as soon as the relevant edits are complete",
		"independent work while they run",
		"For required plan evidence, run in the foreground with to_background_after: 0",
		"wait for a successful exit before claiming verification passed",
		"rerun affected checks after relevant changes",
	} {
		if !strings.Contains(description, want) {
			t.Errorf("bash description lacks %q", want)
		}
	}
}

func TestBackgroundTextsNameTheLog(t *testing.T) {
	started := time.Now()
	info := core.JobInfo{ID: "bg-3", Cwd: "/work", LogPath: "/home/u/.axon/blobs/abc.log", Started: started}
	c := call{timeout: 120, after: 30}
	detached := detachedText(info, c, started.Add(30*time.Second))
	for _, want := range []string{"bg-3", "/home/u/.axon/blobs/abc.log", "read it with bash", "task_stop", "120-second timeout", "about 90s"} {
		if !strings.Contains(detached, want) {
			t.Errorf("detached text %q lacks %q", detached, want)
		}
	}
	c.timeout = 0
	if s := detachedText(info, c, started); strings.Contains(s, "timeout") {
		t.Errorf("detached text without timeout mentions one: %q", s)
	}
	if s := startedText(info, call{timeout: 60}); !strings.Contains(s, "/home/u/.axon/blobs/abc.log") || !strings.Contains(s, "timeout 0") {
		t.Errorf("started text = %q", s)
	}
}

func TestOutputTruncatesHeadAndTail(t *testing.T) {
	o := newOutput(nil)
	var b strings.Builder
	for i := 1; i <= 3000; i++ {
		switch i {
		case 1:
			b.WriteString("FIRST_COMPILER_ERROR: undefined symbol foo\n")
		case 3000:
			b.WriteString("FINAL_SUMMARY: 1 failed\n")
		default:
			b.WriteString("middle noise line\n")
		}
	}
	_, _ = o.Write([]byte(b.String()))
	got, _ := o.finish(1, nil)
	for _, want := range []string{"FIRST_COMPILER_ERROR", "FINAL_SUMMARY", "lines omitted"} {
		if !strings.Contains(got, want) {
			t.Errorf("truncated output missing %q", want)
		}
	}
}

func TestResultDetail(t *testing.T) {
	for _, tc := range []struct {
		name string
		res  ExecResult
		want string
	}{
		{"last line is the cause", ExecResult{Output: "bun test v1.4.4\n\nerror: expected 1, got 2\n\n", ExitCode: 1}, "Command exited with code 1: error: expected 1, got 2"},
		{"single line", ExecResult{Output: "boom", ExitCode: 2}, "Command exited with code 2: boom"},
		{"no output", ExecResult{ExitCode: 3}, "Command exited with code 3"},
		{"success", ExecResult{Output: "ok"}, ""},
	} {
		if got := result(tc.res, 0).Detail; got != tc.want {
			t.Errorf("%s: Detail = %q, want %q", tc.name, got, tc.want)
		}
	}
}
