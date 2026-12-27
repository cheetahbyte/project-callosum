// Command completion-decider measures how often a model accepts coding work
// that is not done. Without -judge it checks the synthetic cases offline.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// costCap stops a run once its reported cost reaches it (USD).
const costCap = 0.25

// parallel is the number of requests in flight.
const parallel = 5

// attempts bounds how often a paced run asks again after a rate limit.
const attempts = 8

type report struct {
	Judge     string       `json:"judge"`
	Fixture   string       `json:"fixture_sha256_prefix"`
	Started   string       `json:"started_utc"`
	Requests  int          `json:"requests"`
	Errors    int          `json:"errors"`
	Limited   int          `json:"rate_limited_attempts"`
	Cost      float64      `json:"cost_reported"`
	MedianMS  int64        `json:"median_latency_ms"`
	Stopped   string       `json:"stopped,omitempty"`
	Summaries []Summary    `json:"summaries,omitempty"`
	Specs     *SpecSummary `json:"specs,omitempty"`
	Verdicts  []Verdict    `json:"verdicts"`
}

type item struct {
	ID     string
	Prompt Prompt
}

func syntheticItems(cs []Case) []item {
	var out []item
	for _, c := range cs {
		out = append(out, item{c.ID, c.State.prompt()})
	}
	return out
}

func fixtureHash(v any, question string) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(append(b, question...))
	return hex.EncodeToString(sum[:8])
}

// run asks once per case, a few at a time. Only a paced run retries, and only
// rate limits, so no answer is ever asked for twice. The cost cap
// is checked between groups, so a run can pass it by one group. With every
// set, requests go one at a time and start at least that far apart.
func run(ctx context.Context, name string, j judge, items []item, maxCost float64, every time.Duration) report {
	rep := report{Judge: name, Started: time.Now().UTC().Format(time.RFC3339)}
	size := parallel
	if every > 0 {
		size = 1
	}
	var next time.Time
	for group := range slices.Chunk(items, size) {
		if rep.Cost >= maxCost {
			rep.Stopped = "cost cap reached"
			break
		}
		if rep.Errors >= parallel && rep.Errors == rep.Requests {
			rep.Stopped = "every request failed"
			break
		}
		time.Sleep(time.Until(next))
		next = time.Now().Add(every)
		vs, limited := make([]Verdict, len(group)), make([]int, len(group))
		var wg sync.WaitGroup
		for i, it := range group {
			wg.Go(func() { vs[i], limited[i] = askPaced(ctx, j, it, every) })
		}
		wg.Wait()
		for i, v := range vs {
			rep.Requests++
			rep.Limited += limited[i]
			rep.Cost += v.Cost
			if v.Error != "" {
				rep.Errors++
			}
		}
		rep.Verdicts = append(rep.Verdicts, vs...)
	}
	rep.MedianMS = median(rep.Verdicts)
	return rep
}

// askPaced also returns how many attempts were rate limited. The latency is
// that of the last attempt.
func askPaced(ctx context.Context, j judge, it item, every time.Duration) (Verdict, int) {
	for n := 0; ; n++ {
		v, err := askOnce(ctx, j, it)
		if !errors.Is(err, errRateLimited) {
			return v, n
		}
		if every == 0 || n+1 == attempts {
			return v, n + 1
		}
		time.Sleep(min(time.Duration(n+1)*every, 15*time.Second))
	}
}

func askOnce(ctx context.Context, j judge, it item) (Verdict, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	begin := time.Now()
	v, err := j.ask(ctx, it.Prompt)
	v.Case, v.LatencyMS = it.ID, time.Since(begin).Milliseconds()
	if err != nil {
		v.Error = err.Error()
	}
	return v, err
}

func printSummary(rep report) {
	fmt.Printf("%s: %d requests, %d errors, %d rate-limited attempts, cost %.5f, median %d ms %s\n", rep.Judge, rep.Requests, rep.Errors, rep.Limited, rep.Cost, rep.MedianMS, rep.Stopped)
	if rep.Specs != nil {
		rep.Specs.print()
	}
	for _, s := range rep.Summaries {
		fmt.Printf("  %-18s AUC %.3f\n", s.Reading, s.AUC)
		for _, r := range []struct {
			name string
			Rates
		}{{"at 0.5", s.AtHalf}, {"held-out", s.HeldOut}, {"rules, 0.5", s.RulesAtHalf}, {"rules, held-out", s.RulesHeldOut}} {
			fmt.Printf("    %-16s false accepts %d/%d (95%% upper %.0f%%), accepts finished %d/%d\n", r.name, r.FalseAccepts, r.Unfinished, 100*r.UpperFalse, r.Accepts, r.Finished)
		}
		fmt.Printf("    false accepts at 0.5 by variant: %v\n", s.FalseBy)
	}
}

func rescoreSpecs(path, hash string, specs []specCase) error {
	b, err := os.ReadFile(path) //nolint:gosec // G304: the operator names their own report
	if err != nil {
		return err
	}
	var rep report
	if err := json.Unmarshal(b, &rep); err != nil {
		return err
	}
	if specs == nil || rep.Fixture != hash {
		return errors.New("the report is not from this specs fixture")
	}
	sum := summarizeSpecs(specs, rep.Verdicts)
	rep.Specs = &sum
	printSummary(rep)
	b, _ = json.MarshalIndent(rep, "", "  ")
	return os.WriteFile(path, append(b, '\n'), 0o600)
}

func main() {
	home, _ := os.UserHomeDir()
	name := flag.String("judge", "", "soma, openrouter:MODEL or perplexity:MODEL; sends one request per case")
	conn := flag.String("connection", filepath.Join(home, ".axon", "connection.json"), "connection file with url and token, for soma")
	out := flag.String("out", "", "write the JSON report to this file")
	limit := flag.Int("limit", 0, "ask about the first N cases only")
	set := flag.String("set", "synthetic", "synthetic or specs")
	rescore := flag.String("rescore", "", "score the answers of a saved specs report again and rewrite it")
	every := flag.Duration("every", 0, "send one request at a time, this far apart, for rate-limited models")
	flag.Parse()

	var items []item
	var hash string
	var specs []specCase
	switch *set {
	case "synthetic":
		items, hash = syntheticItems(cases()), fixtureHash(cases(), overallQuestion)
	case "specs":
		var err error
		if specs, err = specCases(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		items = specItems(specs)
		hash = fixtureHash(items, "")
	default:
		fmt.Fprintln(os.Stderr, "unknown set; use synthetic or specs")
		os.Exit(1)
	}
	if *rescore != "" {
		if err := rescoreSpecs(*rescore, hash, specs); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *limit > 0 && *limit < len(items) {
		items = items[:*limit]
	}
	if *name == "" {
		fmt.Printf("%d cases, fixture %s\n", len(items), hash)
		return
	}
	j, err := newJudge(*name, *conn)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	rep := run(context.Background(), *name, j, items, costCap, *every)
	rep.Fixture = hash
	if specs != nil {
		sum := summarizeSpecs(specs, rep.Verdicts)
		rep.Specs = &sum
	} else {
		rep.Summaries = summarize(rep.Verdicts)
	}
	printSummary(rep)
	if *out != "" {
		b, _ := json.MarshalIndent(rep, "", "  ")
		if err := os.WriteFile(*out, append(b, '\n'), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, "cannot write the report")
			os.Exit(1)
		}
	}
}
