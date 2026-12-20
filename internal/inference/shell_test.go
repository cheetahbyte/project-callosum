package inference

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
)

const (
	commandSentinel = "secret-command-7d3e"
	outputSentinel  = "secret-output-a40f"
)

// shellReply answers every shell call with result.
func shellReply(result string) func(context.Context, string, json.RawMessage) (string, error) {
	return func(context.Context, string, json.RawMessage) (string, error) { return result, nil }
}

func runShell(t *testing.T, fn func(context.Context, string, json.RawMessage) (string, error)) (*fixture, *handler, *recorder, Result) {
	t.Helper()
	f := newFixture(t, scripted(
		toolReply("", callBlock("call-1", "shell", `{"command":"`+commandSentinel+`"}`)),
		reply("Done.", soma.StopEnd, nil),
	))
	h := &handler{fn: fn}
	rec := &recorder{}
	ctx, _ := deadlineCtx(t, 5*time.Second)
	res, err := RunNative(ctx, f.config(), "run it", rec.observe, h.call)
	if err != nil {
		t.Fatal(err)
	}
	return f, h, rec, res
}

func assertNoShellLeak(t *testing.T, rec *recorder, res Result) {
	t.Helper()
	assertNoLeak(t, rec, res)
	dump := fmt.Sprintf("%+v %+v", rec.all(), res)
	for _, s := range []string{commandSentinel, outputSentinel} {
		if strings.Contains(dump, s) {
			t.Fatalf("events or result leak %q: %s", s, dump)
		}
	}
}

func TestRunNativeOffersShellWithStrictSchemaAndCanonicalArgs(t *testing.T) {
	f := newFixture(t, scripted(
		toolReply("", callBlock("call-1", "shell", `{"timeout_seconds":120,"cwd":"sub","command":"`+commandSentinel+`"}`)),
		reply("Done.", soma.StopEnd, nil),
	))
	h := &handler{fn: shellReply(`{"status":"exited","exit_code":0,"stdout":"","stderr":"","truncated":false}`)}
	ctx, _ := deadlineCtx(t, 5*time.Second)
	if _, err := RunNative(ctx, f.config(), "go", nil, h.call); err != nil {
		t.Fatal(err)
	}
	want := []invocation{{"shell", `{"command":"` + commandSentinel + `","cwd":"sub","timeout_seconds":120}`}}
	if got := h.invocations(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("invocations = %v", got)
	}
	var names []string
	for _, ts := range f.bodies[0].Request.Tools {
		names = append(names, ts.Name)
		if ts.Name != "shell" {
			continue
		}
		var schema struct {
			Required   []string `json:"required"`
			Properties map[string]struct {
				Type    string `json:"type"`
				Minimum *int   `json:"minimum"`
				Maximum *int   `json:"maximum"`
			} `json:"properties"`
			Additional *bool `json:"additionalProperties"`
		}
		if err := json.Unmarshal(ts.Schema, &schema); err != nil || schema.Additional == nil || *schema.Additional {
			t.Fatalf("shell schema is not strict: %s", ts.Schema)
		}
		timeout := schema.Properties["timeout_seconds"]
		if fmt.Sprint(schema.Required) != "[command]" || schema.Properties["cwd"].Type != "string" ||
			timeout.Type != "integer" || timeout.Minimum == nil || *timeout.Minimum != 1 || timeout.Maximum == nil || *timeout.Maximum != 1800 {
			t.Fatalf("shell schema = %s", ts.Schema)
		}
		if !strings.Contains(ts.Description, "not a sandbox") {
			t.Fatalf("shell description implies isolation: %q", ts.Description)
		}
	}
	if fmt.Sprint(names) != "[list read find grep write edit shell]" {
		t.Fatalf("tools = %v", names)
	}
}

func TestShellArgumentsAreStrict(t *testing.T) {
	for _, args := range []string{
		`{}`, `{"command":""}`, `{"command":1}`, `{"command":null}`, `{"command":"x","cwd":""}`,
		`{"command":"x","timeout_seconds":0}`, `{"command":"x","timeout_seconds":1801}`, `{"command":"x","timeout_seconds":-1}`,
		`{"command":"x","timeout_seconds":1.5}`, `{"command":"x","timeout_seconds":"5"}`, `{"command":"x","path":"."}`,
		`{"command":"x","command":"y"}`,
	} {
		if _, reason := canonicalArgs("shell", json.RawMessage(args)); reason == "" {
			t.Errorf("shell args %s accepted", args)
		}
	}
	if got, reason := canonicalArgs("shell", json.RawMessage(`{"command":"x","timeout_seconds":1}`)); reason != "" || string(got) != `{"command":"x","timeout_seconds":1}` {
		t.Fatalf("got %s, %q", got, reason)
	}
}

func TestOnlyRunNativeOffersOrDispatchesShell(t *testing.T) {
	runs := map[string]func(context.Context, Config, string, Observer, func(context.Context, string, json.RawMessage) (string, error)) (Result, error){
		"RunWithTools": RunWithTools, "RunWithWrites": RunWithWrites,
	}
	for name, run := range runs {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, scripted(
				toolReply("", callBlock("call-1", "shell", `{"command":"`+commandSentinel+`"}`)),
				reply("Ok.", soma.StopEnd, nil),
			))
			h := &handler{fn: shellReply(`{"status":"exited","exit_code":0,"stdout":"","stderr":"","truncated":false}`)}
			rec := &recorder{}
			ctx, _ := deadlineCtx(t, 5*time.Second)
			res, err := run(ctx, f.config(), "go", rec.observe, h.call)
			if err != nil {
				t.Fatal(err)
			}
			if res.Outcome != OutcomeCompleted || len(h.invocations()) != 0 {
				t.Fatalf("result = %+v, invocations = %v", res, h.invocations())
			}
			for _, b := range f.bodies {
				for _, ts := range b.Request.Tools {
					if ts.Name == "shell" {
						t.Fatal("shell offered without a native grant")
					}
				}
			}
			ti := finishedTools(rec)
			if len(ti) != 1 || ti[0].Name != "unknown" || ti[0].Outcome != ToolRejected || ti[0].ShellStatus != "" || ti[0].ExitCode != nil {
				t.Fatalf("tool events = %+v", ti)
			}
			if m := f.bodies[1].Request.Messages[2]; !m.IsError || strings.Contains(m.Text(), "shell") {
				t.Fatalf("rejection = %q", m.Text())
			}
		})
	}
}

func TestShellOutcomesAreReportedAsSafeMetadata(t *testing.T) {
	out := `"stdout":"` + outputSentinel + `","stderr":"` + outputSentinel + `"`
	cases := []struct {
		name      string
		result    string
		outcome   ToolOutcome
		status    string
		exitCode  int // -1: none
		truncated bool
		isError   bool
	}{
		{"success", `{"status":"exited","exit_code":0,` + out + `,"truncated":false}`, ToolOK, "exited", 0, false, false},
		{"nonzero exit", `{"status":"exited","exit_code":3,` + out + `,"truncated":false}`, ToolOK, "exited", 3, false, false},
		{"truncated output", `{"status":"exited","exit_code":0,` + out + `,"truncated":true}`, ToolOK, "exited", 0, true, false},
		{"timeout", `{"status":"timeout",` + out + `,"truncated":false}`, ToolError, "timeout", -1, false, true},
		{"launch failure", `{"status":"launch_failed","stdout":"","stderr":"` + outputSentinel + `","truncated":false}`, ToolError, "launch_failed", -1, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, h, rec, res := runShell(t, shellReply(tc.result))
			if res.Outcome != OutcomeCompleted || len(h.invocations()) != 1 {
				t.Fatalf("result = %+v", res)
			}
			ti := finishedTools(rec)
			if len(ti) != 1 || ti[0].Name != "shell" || ti[0].Outcome != tc.outcome || ti[0].ShellStatus != tc.status || ti[0].Truncated != tc.truncated || ti[0].ChangedPath != "" {
				t.Fatalf("tool events = %+v", ti)
			}
			if tc.exitCode < 0 && ti[0].ExitCode != nil || tc.exitCode >= 0 && (ti[0].ExitCode == nil || *ti[0].ExitCode != tc.exitCode) {
				t.Fatalf("exit code = %v, want %d", ti[0].ExitCode, tc.exitCode)
			}
			m := f.bodies[1].Request.Messages[2]
			if m.IsError != tc.isError || !strings.Contains(m.Text(), `"status":"`+tc.status+`"`) || !strings.Contains(m.Text(), outputSentinel) {
				t.Fatalf("model result = %+v", m)
			}
			assertNoShellLeak(t, rec, res)
		})
	}
}

func TestShellResultTextIsCanonical(t *testing.T) {
	f, _, _, _ := runShell(t, shellReply(`{"truncated":false,"stderr":"","stdout":"a<b","exit_code":0,"status":"exited"}`))
	if got := f.bodies[1].Request.Messages[2].Text(); got != `{"status":"exited","exit_code":0,"stdout":"a<b","stderr":"","truncated":false}` {
		t.Fatalf("model result = %s", got)
	}
}

func TestMalformedShellResultsAreErrorsWithoutMetadata(t *testing.T) {
	for _, result := range []string{
		"done", `{"status":"exited","stdout":"","stderr":"","truncated":false}`,
		`{"status":"timeout","exit_code":1,"stdout":"","stderr":"","truncated":false}`,
		`{"status":"crashed","stdout":"","stderr":"","truncated":false}`,
		`{"status":"exited","exit_code":0,"stdout":"","truncated":false}`,
		`{"status":"exited","exit_code":0,"stdout":"","stderr":"","truncated":"no"}`,
		`{"status":"exited","exit_code":1.5,"stdout":"","stderr":"","truncated":false}`,
		`{"status":"exited","exit_code":0,"stdout":"","stderr":"","truncated":false,"command":"x"}`,
		`{"status":"exited","exit_code":0,"stdout":"","stderr":"","truncated":false} {}`,
		`{"status":"exited","exit_code":0,"stdout":null,"stderr":"","truncated":false}`,
	} {
		t.Run(result, func(t *testing.T) {
			f, _, rec, res := runShell(t, shellReply(result))
			ti := finishedTools(rec)
			if res.Outcome != OutcomeCompleted || len(ti) != 1 || ti[0].Outcome != ToolError || ti[0].ShellStatus != "" || ti[0].ExitCode != nil {
				t.Fatalf("result = %+v, tool events = %+v", res, ti)
			}
			if m := f.bodies[1].Request.Messages[2]; !m.IsError || !strings.Contains(m.Text(), "may have run") {
				t.Fatalf("model result = %+v", m)
			}
		})
	}
}

func TestShellHandlerErrorIsReportedWithoutStatus(t *testing.T) {
	f, _, rec, _ := runShell(t, func(context.Context, string, json.RawMessage) (string, error) {
		return "", errors.New("another writer holds the workspace")
	})
	ti := finishedTools(rec)
	if len(ti) != 1 || ti[0].Outcome != ToolError || ti[0].ShellStatus != "" || ti[0].ExitCode != nil {
		t.Fatalf("tool events = %+v", ti)
	}
	if m := f.bodies[1].Request.Messages[2]; !m.IsError || !strings.Contains(m.Text(), "another writer") {
		t.Fatalf("model result = %+v", m)
	}
}

func TestCancellationDuringShell(t *testing.T) {
	two := toolReply("",
		callBlock("call-1", "shell", `{"command":"`+commandSentinel+`"}`),
		callBlock("call-2", "shell", `{"command":"`+commandSentinel+`"}`))

	t.Run("reported cancellation", func(t *testing.T) {
		f := newFixture(t, scripted(two))
		ctx, cancel := deadlineCtx(t, 5*time.Second)
		h := &handler{fn: func(context.Context, string, json.RawMessage) (string, error) {
			cancel()
			return `{"status":"cancelled","stdout":"` + outputSentinel + `","stderr":"","truncated":false}`, nil
		}}
		rec := &recorder{}
		res, _ := RunNative(ctx, f.config(), "go", rec.observe, h.call)
		if res.Outcome != OutcomeCancelled || len(h.invocations()) != 1 {
			t.Fatalf("result = %+v, invocations = %d", res, len(h.invocations()))
		}
		ti := finishedTools(rec)
		if len(ti) != 1 || ti[0].Outcome != ToolCancelled || ti[0].ShellStatus != "cancelled" || ti[0].ExitCode != nil {
			t.Fatalf("tool events = %+v", ti)
		}
		if _, posts, _ := f.counts(); posts != 1 {
			t.Fatalf("posts = %d", posts)
		}
		assertNoShellLeak(t, rec, res)
	})
	t.Run("handler error after cancellation", func(t *testing.T) {
		f := newFixture(t, scripted(two))
		ctx, cancel := deadlineCtx(t, 5*time.Second)
		h := &handler{fn: func(ctx context.Context, _ string, _ json.RawMessage) (string, error) {
			cancel()
			return "", ctx.Err()
		}}
		rec := &recorder{}
		res, _ := RunNative(ctx, f.config(), "go", rec.observe, h.call)
		if res.Outcome != OutcomeCancelled || len(h.invocations()) != 1 {
			t.Fatalf("result = %+v, invocations = %d", res, len(h.invocations()))
		}
		ti := finishedTools(rec)
		if len(ti) != 1 || ti[0].Outcome != ToolCancelled || ti[0].ShellStatus != "" || ti[0].ExitCode != nil {
			t.Fatalf("tool events = %+v", ti)
		}
	})
}

func TestRunNativeRejectsInvalidInputBeforeDispatch(t *testing.T) {
	f := newFixture(t, scripted())
	ctx, _ := deadlineCtx(t, time.Second)
	if _, err := RunNative(ctx, f.config(), "go", nil, nil); err == nil {
		t.Fatal("nil handler accepted")
	}
	if n, _, _ := f.counts(); n != 0 {
		t.Fatalf("requests = %d", n)
	}
}
