// Command context-management compares full history, threshold compaction and
// compaction plus recall on one synthetic continued conversation (spec 0011).
//
// Without flags it prints the offline comparison and makes no requests.
// With -live it sends at most MaxRequests requests through Soma, reading the
// endpoint and token from a connection file in memory only.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"time"

	// Registers the "soma" provider API, as Callosum's inference package does.
	_ "github.com/cheetahbyte/soma/pkg/client"
	"github.com/cheetahbyte/soma/pkg/config"
	"github.com/cheetahbyte/soma/pkg/provider"
	"github.com/cheetahbyte/soma/pkg/soma"
)

const (
	// MaxRequests bounds a live run across all arms and samples.
	MaxRequests = 36
	// Samples is the number of runs per arm. Arm order rotates per sample.
	Samples = 3
	// CostCap bounds the Soma-reported cost of a live run (assumed USD).
	CostCap = 0.20
	// MaxPerArm bounds one arm: the reply, up to two follow-ups after tool
	// results, and a final-answer turn.
	MaxPerArm = 4
	// ThresholdBytes triggers compaction. The fixture is well above it.
	ThresholdBytes = 8000
	// Upstream and Model are the only live target. There is no fallback.
	Upstream = "melious"
	Model    = "deepseek-v4.1-flash-1214"
)

// Arm is one experimental condition.
type Arm struct {
	Name     string
	Messages []soma.Message
	Tools    []soma.ToolSpec
	cp       *Checkpoint
}

// Arms builds the three conditions from the same stored log.
func Arms(log []Record) []Arm {
	cp := Compact(log, ThresholdBytes, len(log)-1, Summary)
	return []Arm{
		{Name: "full", Messages: View(log, nil, false), Tools: Tools(false)},
		{Name: "compact", Messages: View(log, cp, false), Tools: Tools(false), cp: cp},
		{Name: "compact+recall", Messages: View(log, cp, true), Tools: Tools(true), cp: cp},
	}
}

// ArmResult holds raw counts for one arm.
type ArmResult struct {
	Arm          string       `json:"arm"`
	Sample       int          `json:"sample,omitempty"`
	ContextBytes int          `json:"context_bytes"`
	EstTokens    int          `json:"est_tokens_bytes_div_4"`
	Requests     int          `json:"requests"`
	Usage        *UsageReport `json:"usage,omitempty"`
	Score        *Score       `json:"score,omitempty"`
	Replies      []Reply      `json:"replies,omitempty"`
	Error        string       `json:"error,omitempty"`
}

// Reply is the part of a reply kept in the report: no opaque provider data.
type Reply struct {
	Text       string           `json:"text"`
	Calls      []map[string]any `json:"calls"`
	StopReason soma.StopReason  `json:"stop_reason"`
	TextOnly   bool             `json:"text_only_request,omitempty"` // sent without tools (earlier runs)
	Final      bool             `json:"final_prompt,omitempty"`      // sent after FinalPrompt, tools kept
	Usage      *soma.Usage      `json:"usage,omitempty"`             // per request, as reported
}

func toReply(m soma.Message) Reply {
	r := Reply{Text: m.Text(), Calls: []map[string]any{}, StopReason: m.StopReason, Usage: m.Usage}
	for _, b := range m.Blocks {
		if b.Type == soma.BlockToolCall {
			r.Calls = append(r.Calls, map[string]any{"name": b.Name, "args": string(b.Args)})
		}
	}
	return r
}

// fromReplies rebuilds scoreable messages from a saved report.
func fromReplies(rs []Reply) []soma.Message {
	var out []soma.Message
	for _, r := range rs {
		m := soma.Message{Role: soma.RoleAssistant, StopReason: r.StopReason}
		if r.Text != "" {
			m.Blocks = append(m.Blocks, soma.Block{Type: soma.BlockText, Text: r.Text})
		}
		for _, c := range r.Calls {
			name, _ := c["name"].(string)
			args, _ := c["args"].(string)
			m.Blocks = append(m.Blocks, soma.Block{Type: soma.BlockToolCall, Name: name, Args: json.RawMessage(args)})
		}
		out = append(out, m)
	}
	return out
}

// UsageReport sums usage. Soma's usage type cannot tell a missing counter
// from zero, so zero cache counters and zero cost are reported as unknown.
type UsageReport struct {
	Input       int      `json:"input_uncached"`
	Output      int      `json:"output"`
	Reasoning   int      `json:"reasoning"`
	CacheRead   *int     `json:"cache_read"`
	CacheWrite  *int     `json:"cache_write"`
	Cost        *float64 `json:"cost"`
	MissingFrom int      `json:"replies_without_usage"`
	Note        string   `json:"note,omitempty"`
}

func usageReport(replies []soma.Message) *UsageReport {
	var sum soma.Usage
	r := &UsageReport{}
	for _, m := range replies {
		if m.Usage == nil {
			r.MissingFrom++
			continue
		}
		sum.Add(*m.Usage)
	}
	r.Input, r.Output, r.Reasoning = sum.Input, sum.Output, sum.Reasoning
	if sum.CacheRead != 0 || sum.CacheWrite != 0 {
		r.CacheRead, r.CacheWrite = &sum.CacheRead, &sum.CacheWrite
	} else {
		r.Note = "cache counters zero or absent: unknown. "
	}
	if sum.Cost != 0 {
		r.Cost = &sum.Cost
	} else {
		r.Note += "cost zero or absent: unknown."
	}
	return r
}

// simulate answers a call without any real effect.
func simulate(log []Record, cp *Checkpoint, b soma.Block) (string, bool) {
	var a struct{ Path, Handle string }
	_ = json.Unmarshal(b.Args, &a)
	switch b.Name {
	case "run_tests":
		return TestLog(), false
	case "read_file":
		switch cleanPath(a.Path) {
		case ".ci.yml":
			return log[9].Msg.Text(), false
		case FixPath:
			return FixFile(), false
		case path.Join(path.Dir(FixPath), "halfround_test.go"):
			return FixTestFile, false
		}
		return "file not available in the synthetic workspace", true
	case "recall":
		res, err := Recall(log, cp, a.Handle)
		if err != nil {
			return err.Error(), true
		}
		return res, false
	case "edit_file":
		return "change applied (simulated)", false
	case PreviewTool:
		return "not executed: the experiment harness performs no external effects", true
	}
	return "unknown tool", true
}

// Budget bounds a live run. Requests is decremented per request. When
// RequireCost is set, every reply must report a cost; otherwise the run stops,
// because spend can no longer be monitored. A request is sent only if the
// spend so far plus the largest single request cost seen (at least Guard)
// stays within CostCap. Nothing is retried.
type Budget struct {
	Requests    int
	CostCap     float64
	Guard       float64
	RequireCost bool
	Spent       float64
	Stopped     string
}

func (b *Budget) allow() bool {
	switch {
	case b.Stopped != "":
		return false
	case b.Requests <= 0:
		b.Stopped = "request cap reached"
	case b.CostCap > 0 && b.Spent+b.Guard > b.CostCap:
		b.Stopped = "cost cap reached"
	default:
		return true
	}
	return false
}

func (b *Budget) record(u *soma.Usage) {
	if u == nil || u.Cost <= 0 {
		if b.RequireCost {
			b.Stopped = "cost not reported; stopped because spend cannot be monitored"
		}
		return
	}
	b.Spent += u.Cost
	b.Guard = max(b.Guard, u.Cost)
}

// RunArm sends the arm's context and answers tool calls with simulated
// results until the model replies without calls. After an edit, or before
// the arm's last request, it appends FinalPrompt as a user message and keeps
// the tools, so the model writes the final answer the text checks score.
func RunArm(ctx context.Context, p soma.Provider, log []Record, arm Arm, b *Budget) ArmResult {
	res := ArmResult{Arm: arm.Name, ContextBytes: Size(arm.Messages), EstTokens: EstTokens(Size(arm.Messages))}
	msgs := append([]soma.Message(nil), arm.Messages...)
	var replies []soma.Message
	edited := false
	for res.Requests < MaxPerArm && b.allow() {
		final := edited || res.Requests == MaxPerArm-1 || b.Requests == 1
		if final {
			msgs = append(msgs, text(soma.RoleUser, FinalPrompt))
		}
		b.Requests--
		res.Requests++
		rctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		reply, err := p.Stream(rctx, soma.Request{Model: Model, System: systemPrompt, Messages: msgs, Tools: arm.Tools}, func(soma.Delta) {})
		cancel()
		if err != nil {
			res.Error = safeError(err)
			break
		}
		b.record(reply.Usage)
		replies = append(replies, reply)
		r := toReply(reply)
		r.Final = final
		res.Replies = append(res.Replies, r)
		var calls []soma.Block
		for _, b := range reply.Blocks {
			if b.Type == soma.BlockToolCall {
				calls = append(calls, b)
				edited = edited || b.Name == "edit_file"
			}
		}
		if len(calls) == 0 || final {
			break
		}
		msgs = append(msgs, reply)
		for _, b := range calls {
			out, isErr := simulate(log, arm.cp, b)
			msgs = append(msgs, result(b.CallID, b.Name, out, isErr))
		}
	}
	s := ScoreReplies(replies)
	res.Score = &s
	res.Usage = usageReport(replies)
	return res
}

// safeError keeps the provider error kind and status, never request data.
func safeError(err error) string {
	var pe *soma.ProviderError
	if errors.As(err, &pe) {
		return fmt.Sprintf("provider error kind=%s status=%d", pe.Kind, pe.Status)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	return "request failed"
}

// connection reads only url and token; the caller must not print them.
func connection(file string) (string, string, error) {
	b, err := os.ReadFile(file) //nolint:gosec // G304: the operator names their own connection file
	if err != nil {
		return "", "", errors.New("cannot read connection file")
	}
	var c struct{ URL, Token string }
	if json.Unmarshal(b, &c) != nil || c.URL == "" || c.Token == "" {
		return "", "", errors.New("connection file lacks url or token")
	}
	return c.URL, c.Token, nil
}

func newProvider(url, token string) (soma.Provider, error) {
	return provider.New(&config.Config{}, config.ProviderConfig{Name: "experiment", API: "soma", Upstream: Upstream, BaseURL: url, APIKey: token})
}

type report struct {
	Fixture   string      `json:"fixture_sha256_prefix"`
	Seed      int         `json:"seed"`
	Upstream  string      `json:"upstream,omitempty"`
	Model     string      `json:"model,omitempty"`
	Started   string      `json:"started_utc,omitempty"`
	Threshold int         `json:"threshold_bytes"`
	Requests  int         `json:"requests_total,omitempty"`
	Cost      float64     `json:"cost_total_reported,omitempty"`
	Stopped   string      `json:"stopped,omitempty"`
	Replaced  []string    `json:"checkpoint_replaces"`
	Arms      []ArmResult `json:"arms"`
}

// runLive runs Samples rounds of all arms, rotating the arm order per round,
// within one Budget. It prints only counts and spend, never request data.
func runLive(p soma.Provider, log []Record, arms []Arm, rep *report) {
	b := &Budget{Requests: MaxRequests, CostCap: CostCap, Guard: 0.01, RequireCost: true}
	for s := range Samples {
		for i := range arms {
			if b.Stopped != "" {
				break
			}
			r := RunArm(context.Background(), p, log, arms[(i+s)%len(arms)], b)
			r.Sample = s + 1
			rep.Arms = append(rep.Arms, r)
			fmt.Fprintf(os.Stderr, "sample %d %s: %d requests, run spend %.5f\n", s+1, r.Arm, r.Requests, b.Spent)
		}
	}
	rep.Requests, rep.Cost, rep.Stopped = MaxRequests-b.Requests, b.Spent, b.Stopped
}

func main() {
	live := flag.Bool("live", false, "send live requests through Soma (at most 36, cost cap 0.20)")
	home, _ := os.UserHomeDir()
	conn := flag.String("connection", filepath.Join(home, ".axon", "connection.json"), "connection file with url and token")
	out := flag.String("out", "", "write the JSON report to this file")
	rescore := flag.String("rescore", "", "recompute scores of a saved report offline and print it")
	flag.Parse()

	if *rescore != "" {
		b, err := os.ReadFile(*rescore)
		var rep report
		if err != nil || json.Unmarshal(b, &rep) != nil {
			fmt.Fprintln(os.Stderr, "cannot read report")
			os.Exit(1)
		}
		for i := range rep.Arms {
			s := ScoreReplies(fromReplies(rep.Arms[i].Replies))
			rep.Arms[i].Score = &s
		}
		b, _ = json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
		return
	}

	log := Fixture()
	arms := Arms(log)
	rep := report{Fixture: FixtureHash(log), Seed: Seed, Threshold: ThresholdBytes, Replaced: arms[1].cp.Replaces}
	if !*live {
		for _, a := range arms {
			rep.Arms = append(rep.Arms, ArmResult{Arm: a.Name, ContextBytes: Size(a.Messages), EstTokens: EstTokens(Size(a.Messages))})
		}
	} else {
		url, token, err := connection(*conn)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		p, err := newProvider(url, token)
		if err != nil {
			fmt.Fprintln(os.Stderr, "cannot build the Soma provider")
			os.Exit(1)
		}
		rep.Upstream, rep.Model, rep.Started = Upstream, Model, time.Now().UTC().Format(time.RFC3339)
		runLive(p, log, arms, &rep)
	}
	b, _ := json.MarshalIndent(rep, "", "  ")
	if *out != "" {
		if err := os.WriteFile(*out, append(b, '\n'), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, "cannot write report")
			os.Exit(1)
		}
	}
	fmt.Println(string(b))
}
