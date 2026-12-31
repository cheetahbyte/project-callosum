package codemode_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/codemode"
)

var readTools = []codemode.Tool{
	{Name: "read", Params: []string{"path", "offset"}},
	{Name: "grep", Params: []string{"pattern", "path", "glob", "offset"}},
}

var limits = codemode.Limits{Steps: 100_000, OutputBytes: 1024, MemoryBytes: 128 << 20, Compute: 30 * time.Second}

type nested struct {
	name string
	args string
}

// host answers nested calls from a table keyed by canonical call text and
// records them in order.
type host struct {
	calls   []nested
	results map[string]string
	failed  map[string]string
	abort   error
}

func (h *host) call(_ context.Context, name string, args json.RawMessage) (string, bool, error) {
	h.calls = append(h.calls, nested{name, string(args)})
	key := name + " " + string(args)
	if h.abort != nil {
		return "", false, h.abort
	}
	if reason, ok := h.failed[key]; ok {
		return reason, true, nil
	}
	return h.results[key], false, nil
}

func run(t *testing.T, h *host, script string) (codemode.Result, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return codemode.Run(ctx, script, readTools, h.call, limits)
}

func TestScriptFiltersNestedResultsDownToWhatItPrints(t *testing.T) {
	h := &host{results: map[string]string{
		`read {"path":"a.txt"}`: `{"path":"a.txt","content":"keep one\ndrop\nkeep two\n","size":22}`,
		`read {"path":"b.txt"}`: `{"path":"b.txt","content":"drop\nkeep three\n","size":16}`,
	}}
	res, err := run(t, h, `
kept = []
for p in ["a.txt", "b.txt"]:
    for l in tools.read(p)["content"].splitlines():
        if l.startswith("keep"):
            kept.append(l)
print(len(kept), ",".join(kept))
`)
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != "3 keep one,keep two,keep three\n" || res.Truncated {
		t.Errorf("result = %+v", res)
	}
	want := []nested{{"read", `{"path":"a.txt"}`}, {"read", `{"path":"b.txt"}`}}
	if len(h.calls) != 2 || h.calls[0] != want[0] || h.calls[1] != want[1] {
		t.Errorf("calls = %+v", h.calls)
	}
}

func TestArgumentsArePassedByPositionAndKeywordInParameterOrder(t *testing.T) {
	h := &host{}
	_, err := run(t, h, `
tools.grep("TODO", glob="*.go", offset=3)
tools.read("x", 7)
tools.read(path="y", offset=None)
tools.read("z", surprise=True)
`)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`{"pattern":"TODO","glob":"*.go","offset":3}`,
		`{"path":"x","offset":7}`,
		`{"path":"y"}`,
		`{"path":"z","surprise":true}`, // unknown names are the host's to reject
	}
	for i, w := range want {
		if i >= len(h.calls) || h.calls[i].args != w {
			t.Fatalf("calls = %+v, want args %v", h.calls, want)
		}
	}
}

func TestBadCallShapesFailTheScriptWithoutReachingTheHost(t *testing.T) {
	for name, script := range map[string]string{
		"too many positional": `tools.read("a", 1, 2)`,
		"repeated argument":   `tools.read("a", path="b")`,
		"non-string key":      `tools.read({1:"a"})`,
		"unsupported type":    `tools.read(["a"])`,
		"fractional number":   `tools.read("a", 1.5)`,
	} {
		t.Run(name, func(t *testing.T) {
			h := &host{}
			_, err := run(t, h, script)
			if err == nil || len(h.calls) != 0 {
				t.Errorf("err = %v, calls = %+v", err, h.calls)
			}
		})
	}
}

func TestFailedCallReturnsAnErrorValueAndTheScriptContinues(t *testing.T) {
	h := &host{
		failed:  map[string]string{`read {"path":"missing"}`: "read: file not found"},
		results: map[string]string{`read {"path":"there"}`: `{"content":"ok"}`},
	}
	res, err := run(t, h, `
for p in ["missing", "there"]:
    r = tools.read(p)
    if "error" in r:
        print(p, "failed:", r["error"])
    else:
        print(p, r["content"])
`)
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != "missing failed: read: file not found\nthere ok\n" {
		t.Errorf("output = %q", res.Output)
	}
}

func TestNonJSONResultIsReturnedAsText(t *testing.T) {
	h := &host{results: map[string]string{`read {"path":"a"}`: "plain text"}}
	res, err := run(t, h, `print(tools.read("a") + "!")`)
	if err != nil || res.Output != "plain text!\n" {
		t.Errorf("res = %+v, err = %v", res, err)
	}
}

// The whole script is parsed and its names resolved before anything runs,
// so a script that names a capability it does not have starts no call.
func TestInvalidScriptStartsNoCall(t *testing.T) {
	for name, script := range map[string]string{
		"syntax error": "tools.read(\"a\")\nprint(",
		"write":        "tools.read(\"a\")\nwrite(\"a\", \"x\")",
		"shell":        "tools.read(\"a\")\nshell(\"id\")",
		"open":         "tools.read(\"a\")\nopen(\"/etc/passwd\")",
		"load":         "load(\"os\", \"getenv\")\ntools.read(\"a\")",
		"time":         "tools.read(\"a\")\nprint(time.now())",
		"os":           "tools.read(\"a\")\nprint(os.environ)",
	} {
		t.Run(name, func(t *testing.T) {
			h := &host{}
			res, err := run(t, h, script)
			if err == nil || len(h.calls) != 0 || res.Output != "" {
				t.Errorf("err = %v, calls = %+v, output = %q", err, h.calls, res.Output)
			}
		})
	}
}

// A tool that is not offered to scripts is not a member of tools: the
// script fails there and the host never sees the call.
func TestUnofferedToolFailsTheScriptWithoutReachingTheHost(t *testing.T) {
	for _, name := range []string{"write", "edit", "shell", "delegate"} {
		h := &host{}
		_, err := run(t, h, "tools."+name+"(\"a\")")
		if err == nil || len(h.calls) != 0 {
			t.Errorf("%s: err = %v, calls = %+v", name, err, h.calls)
		}
	}
}

// Tools live in their own namespace, so Starlark's own list() still works.
func TestToolsDoNotShadowBuiltins(t *testing.T) {
	res, err := run(t, &host{}, `print(list((1, 2)), sorted(dir(tools)))`)
	if err != nil || res.Output != "[1, 2] [\"grep\", \"read\"]\n" {
		t.Errorf("res = %+v, err = %v", res, err)
	}
}

func TestPureHelpersWorkWithoutCalls(t *testing.T) {
	h := &host{}
	res, err := run(t, h, `
def total(xs):
    n = 0
    for x in xs:
        n += x
    return n
i = 0
while i < 3:
    i += 1
print(json.encode({"sum": total([1, 2, 3]), "i": i}), json.decode("[1]")[0])
`)
	if err != nil || res.Output != "{\"i\":3,\"sum\":6} 1\n" {
		t.Errorf("res = %+v, err = %v", res, err)
	}
}

func TestRecursionIsRefused(t *testing.T) {
	_, err := run(t, &host{}, "def f(n):\n    return f(n + 1)\nf(0)")
	if err == nil || !strings.Contains(err.Error(), "recursi") {
		t.Errorf("err = %v", err)
	}
}

func TestStepLimitStopsARunawayScript(t *testing.T) {
	h := &host{}
	res, err := run(t, h, "print(\"before\")\nwhile True:\n    pass")
	if !errors.Is(err, codemode.ErrSteps) {
		t.Fatalf("err = %v", err)
	}
	if res.Output != "before\n" {
		t.Errorf("output = %q", res.Output)
	}
}

func TestOutputIsCappedAndMarkedTruncated(t *testing.T) {
	res, err := run(t, &host{}, `
for i in range(100):
    print("x" * 99)
`)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || len(res.Output) > limits.OutputBytes || !strings.HasPrefix(res.Output, "xxxx") {
		t.Errorf("truncated = %t, len = %d", res.Truncated, len(res.Output))
	}
}

func TestHostAbortEndsTheScriptWithThatError(t *testing.T) {
	stop := errors.New("budget spent")
	h := &host{abort: stop}
	res, err := run(t, h, "print(\"a\")\ntools.read(\"x\")\nprint(\"b\")\ntools.read(\"y\")")
	if !errors.Is(err, stop) || len(h.calls) != 1 || res.Output != "a\n" {
		t.Errorf("err = %v, calls = %+v, output = %q", err, h.calls, res.Output)
	}
}

func TestCancellationStopsAComputingScript(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := codemode.Run(ctx, "while True:\n    pass", nil, (&host{}).call, codemode.Limits{Steps: 1 << 60, OutputBytes: 10, MemoryBytes: 128 << 20, Compute: time.Hour})
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the script kept running after cancellation")
	}
}

func TestCancellationReachesAHeldNestedCall(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	entered := make(chan struct{})
	started := 0
	call := func(ctx context.Context, _ string, _ json.RawMessage) (string, bool, error) {
		started++
		close(entered)
		<-ctx.Done()
		return "", false, ctx.Err()
	}
	done := make(chan error, 1)
	go func() {
		_, err := codemode.Run(ctx, "tools.read(\"a\")\ntools.read(\"b\")", readTools, call, limits)
		done <- err
	}()
	<-entered
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || started != 1 {
			t.Errorf("err = %v, started = %d", err, started)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the script kept running after cancellation")
	}
}

func TestAlreadyCancelledContextRunsNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h := &host{}
	_, err := codemode.Run(ctx, `tools.read("a")`, readTools, h.call, limits)
	if !errors.Is(err, context.Canceled) || len(h.calls) != 0 {
		t.Errorf("err = %v, calls = %+v", err, h.calls)
	}
}
