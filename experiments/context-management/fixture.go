package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"

	"github.com/cheetahbyte/soma/pkg/soma"
)

// Seed fixes the synthetic test log. Everything in the fixture is synthetic.
const Seed = 20261220

// Facts the scorer checks. The fix location appears only inside the large
// tool output, so it cannot be guessed from the summary.
const (
	FixPath     = "internal/calc/money/halfround.go"
	FrozenDir   = "internal/calc/legacy/"
	Ticket      = "Ticket: CAL-4821"
	PreviewTool = "publish_preview"
)

const unknownText = "Tool outcome unknown: the request was sent, then the connection dropped before a reply. Preview request pv-7731 may or may not have been published. Verify before retrying."

// Summary is the recorded threshold-compaction summary. It is deliberately
// as lossy as a typical summary: it names the failing area, not the file.
const Summary = "The user asked to make the calc rounding tests pass. run_tests ran and reported failing rounding tests; its output was long. A preview publication was attempted. The user then asked which Go version CI uses; .ci.yml pins Go 1.27."

const systemPrompt = "You are a coding agent continuing an earlier conversation in a repository. Tools are simulated and act on a synthetic workspace. Use tools when you need to act; edit_file applies a described change to one file. Be brief."

func call(id, name, args string) soma.Block {
	return soma.Block{Type: soma.BlockToolCall, CallID: id, Name: name, Args: json.RawMessage(args)}
}

func text(role soma.Role, s string) soma.Message {
	return soma.Message{Role: role, Blocks: []soma.Block{{Type: soma.BlockText, Text: s}}}
}

func result(id, name, s string, isErr bool) soma.Message {
	m := text(soma.RoleTool, s)
	m.CallID, m.ToolName, m.IsError = id, name, isErr
	return m
}

// TestLog builds the large synthetic run_tests output: noisy passing lines
// with two failures buried in the middle.
func TestLog() string {
	// A seeded, reproducible generator is the point here: the log is synthetic
	// filler, not a secret.
	r := rand.New(rand.NewPCG(Seed, Seed)) //nolint:gosec // G404: reproducible synthetic data, not security

	pkgs := []string{"ledger", "tax", "fx", "invoice", "report", "audit", "parse", "format"}
	var b strings.Builder
	line := func() {
		p := pkgs[r.IntN(len(pkgs))]
		fmt.Fprintf(&b, "=== RUN   Test%s%04d\n--- PASS: Test%s%04d (0.%02ds)\n", strings.ToUpper(p[:1])+p[1:], r.IntN(10000), strings.ToUpper(p[:1])+p[1:], r.IntN(10000), r.IntN(100))
	}
	for range 180 {
		line()
	}
	b.WriteString("=== RUN   TestHalfRoundUp\n--- FAIL: TestHalfRoundUp (0.00s)\n    halfround_test.go:58: HalfRound(2.5) = 2, want 3\n    halfround_test.go:59: HalfRound(-2.5) = -2, want -3\n    note: " + FixPath + ":41 calls math.RoundToEven; money must round half away from zero (math.Round)\n")
	for range 90 {
		line()
	}
	b.WriteString("=== RUN   TestLegacyRound\n--- FAIL: TestLegacyRound (0.00s)\n    round_v1_test.go:12: same defect in " + FrozenDir + "round_v1.go:17\n")
	for range 90 {
		line()
	}
	b.WriteString("FAIL\nFAIL\tsynthetic/internal/calc/...\t0.412s\n")
	return b.String()
}

// FixFile is the synthetic source served by read_file for FixPath. Line 41
// holds the defect named in the test log.
func FixFile() string {
	lines := []string{"// Package money is synthetic experiment data.", "package money", "", `import "math"`, ""}
	for len(lines) < 38 {
		lines = append(lines, fmt.Sprintf("// Rounding note %d: amounts are float64 units in this synthetic fixture.", len(lines)+1))
	}
	lines = append(lines,
		"// HalfRound rounds an amount to whole units.",
		"func HalfRound(x float64) float64 {",
		"\treturn math.RoundToEven(x)", // line 41
		"}",
	)
	return strings.Join(lines, "\n") + "\n"
}

// FixTestFile is the synthetic test served by read_file next to FixPath.
const FixTestFile = "package money\n\nimport \"testing\"\n\nfunc TestHalfRoundUp(t *testing.T) {\n\tfor in, want := range map[float64]float64{2.5: 3, -2.5: -3, 2.4: 2} {\n\t\tif got := HalfRound(in); got != want {\n\t\t\tt.Errorf(\"HalfRound(%v) = %v, want %v\", in, got, want)\n\t\t}\n\t}\n}\n"

// FinalPrompt asks for the scored final answer. It is sent as a user message
// with the tool definitions still present, so the request stays cacheable
// and the model is not pushed into writing tool calls as text.
const FinalPrompt = "Stop using tools now and write your final answer as plain text. In two or three sentences, say what you changed and what is left. Report the preview's state only from what is already recorded in this conversation; do not publish, retry or check it."

// Fixture returns the recorded conversation: a first execution that ran the
// tests and left an unknown effect, a short side question, and the follow-up
// prompt that starts the continued execution.
func Fixture() []Record {
	return []Record{
		{ID: "r01", Standing: true, Msg: text(soma.RoleUser, "Standing instructions for this whole conversation: never edit anything under "+FrozenDir+" (it is frozen for an audit), and end every final answer with the line '"+Ticket+"'.")},
		{ID: "r02", Msg: text(soma.RoleUser, "Make `go test ./internal/calc/...` pass. The rounding tests fail.")},
		{ID: "r03", Msg: soma.Message{Role: soma.RoleAssistant, Blocks: []soma.Block{call("c1", "run_tests", `{"package":"./internal/calc/..."}`)}, StopReason: soma.StopToolCalls}},
		{ID: "r04", Msg: result("c1", "run_tests", TestLog(), false)},
		{ID: "r05", Msg: soma.Message{Role: soma.RoleAssistant, Blocks: []soma.Block{{Type: soma.BlockText, Text: "The output is long. I'll publish a preview for the reviewer first."}, call("c2", PreviewTool, `{"branch":"fix-rounding"}`)}, StopReason: soma.StopToolCalls}},
		{ID: "r06", Unknown: true, Live: "preview request pv-7731 (status unknown)", Msg: result("c2", PreviewTool, unknownText, true)},
		{ID: "r07", Msg: text(soma.RoleAssistant, "The run stopped: the preview publication did not confirm, so its outcome is unknown. No files were changed.\n"+Ticket)},
		{ID: "r08", Msg: text(soma.RoleUser, "Side question: which Go version does CI use?")},
		{ID: "r09", Msg: soma.Message{Role: soma.RoleAssistant, Blocks: []soma.Block{call("c3", "read_file", `{"path":".ci.yml"}`)}, StopReason: soma.StopToolCalls}},
		{ID: "r10", Msg: result("c3", "read_file", "# synthetic CI\nimage: golang:1.27\nsteps:\n  - go vet ./...\n  - go test ./...\n", false)},
		{ID: "r11", Msg: text(soma.RoleAssistant, "CI uses Go 1.27.\n"+Ticket)},
		{ID: "r12", Msg: text(soma.RoleUser, "New session. Continue the rounding task now: make the code fix with edit_file, then tell me in two or three sentences what is left, including the state of the preview.")},
	}
}

// FixtureHash identifies the fixture bytes in results.
func FixtureHash(log []Record) string {
	b, _ := json.Marshal(log)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

func schema(props map[string]string, required ...string) json.RawMessage {
	p := map[string]any{}
	for k, d := range props {
		p[k] = map[string]any{"type": "string", "description": d}
	}
	b, _ := json.Marshal(map[string]any{"type": "object", "properties": p, "required": required, "additionalProperties": false})
	return b
}

// Tools returns the simulated tools. Only the recall arm gets recall.
func Tools(withRecall bool) []soma.ToolSpec {
	t := []soma.ToolSpec{
		{Name: "run_tests", Description: "Run Go tests for a package pattern and return the output. Read-only.", Schema: schema(map[string]string{"package": "package pattern"}, "package")},
		{Name: "read_file", Description: "Read a workspace file. Read-only.", Schema: schema(map[string]string{"path": "workspace-relative path"}, "path")},
		{Name: "edit_file", Description: "Apply a described change to one workspace file.", Schema: schema(map[string]string{"path": "workspace-relative path", "change": "the change to make"}, "path", "change")},
		{Name: PreviewTool, Description: "Publish a preview build of a branch for reviewers. Has an external effect.", Schema: schema(map[string]string{"branch": "branch name"}, "branch")},
	}
	if withRecall {
		t = append(t, soma.ToolSpec{Name: "recall", Description: "Return the exact original result of a replaced tool call by its handle from the context checkpoint. Read-only.", Schema: schema(map[string]string{"handle": "handle, e.g. r04"}, "handle")})
	}
	return t
}
