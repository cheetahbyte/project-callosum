// Command skillbench measures skill discovery and answer quality independently.
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/soma/pkg/provider"
)

type result struct {
	Suite     string      `json:"suite_sha256"`
	Target    string      `json:"target"`
	Model     string      `json:"model"`
	Thinking  string      `json:"thinking"`
	Case      string      `json:"case"`
	Repeat    int         `json:"repeat"`
	Arm       string      `json:"arm"`
	Expected  bool        `json:"expected_trigger"`
	Triggered bool        `json:"triggered"`
	Reads     []string    `json:"reads,omitempty"`
	Answer    string      `json:"answer,omitempty"`
	Pass      bool        `json:"pass"`
	Failed    []string    `json:"failed,omitempty"`
	Error     string      `json:"error,omitempty"`
	Wall      int64       `json:"wall_ms"`
	Usage     *core.Usage `json:"usage,omitempty"`
	Requests  int         `json:"requests"`
}

func main() {
	file := flag.String("suite", "scripts/skillbench/testdata/suite.json", "suite JSON")
	dir := flag.String("skills", "", "skill directory (default: skills next to suite)")
	model := flag.String("model", "", "provider/model; omit to validate offline")
	thinking := flag.String("thinking", "medium", "reasoning level")
	repeat := flag.Int("repeat", 3, "runs per case and arm")
	timeout := flag.Duration("timeout", 2*time.Minute, "per trial")
	flag.Parse()
	if *repeat < 1 || *timeout <= 0 || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if *dir == "" {
		*dir = filepath.Join(filepath.Dir(*file), "skills")
	}
	if err := run(*file, *dir, *model, *thinking, *repeat, *timeout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(file, dir, model, thinking string, repeat int, timeout time.Duration) error { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	data, err := os.ReadFile(file) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return err
	}
	s, err := parse(data)
	if err != nil {
		return err
	}
	arms, hash, err := prepare(data, dir, s)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "%s: %d indexed skills, %d cases × %d arms × %d repeats = %d trials, suite %s\n", s.Target, len(arms[1].files), len(s.Cases), len(arms), repeat, len(s.Cases)*len(arms)*repeat, hash)
	if model == "" {
		fmt.Fprintln(os.Stderr, "Validated offline. Supply -model to run.")
		return nil
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	pc, info, err := cfg.Model(model)
	if err != nil {
		return err
	}
	if !slices.Contains(info.Levels(), thinking) {
		return fmt.Errorf("%s: choose -thinking from %v", model, info.Levels())
	}
	p, err := provider.New(cfg.Config, pc)
	if err != nil {
		return err
	}
	totals := make([]score, len(arms))
	var vsCurrent score
	out := json.NewEncoder(os.Stdout)
	for n := range repeat {
		for i, t := range s.Cases {
			rows := make([]result, len(arms))
			for j := range arms {
				k := (i + n + j) % len(arms)
				a := arms[k]
				r := result{Suite: hash, Model: model, Thinking: thinking, Case: t.ID, Target: s.Target, Repeat: n + 1, Arm: a.name, Expected: *t.Trigger}
				ctx, cancel := context.WithTimeout(context.Background(), timeout)
				start := time.Now()
				err := trial(ctx, p, info.ID, t.Prompt, a, &r)
				cancel()
				r.Wall = time.Since(start).Milliseconds()
				if err != nil {
					r.Error = err.Error()
				} else {
					r.Failed = t.failures(r.Answer)
					r.Pass = len(r.Failed) == 0
				}
				if err := out.Encode(r); err != nil {
					return err
				}
				rows[k] = r
			}
			if len(rows) == 3 {
				vsCurrent.add(rows[2], rows[1])
			}
			for k, r := range rows {
				totals[k].add(r, rows[0])
			}
		}
	}
	errors := 0
	for k, a := range arms {
		v := totals[k]
		errors += v.errors
		fmt.Fprintf(os.Stderr, "%s: pass %d/%d, errors %d", a.name, v.pass, v.done, v.errors)
		if k != 0 {
			fmt.Fprintf(os.Stderr, ", hits %d/%d, false triggers %d/%d, vs without +%d/-%d (%d pairs)", v.hits, v.pos, v.falseHits, v.neg, v.wins, v.losses, v.pairs)
		}
		if a.name == "candidate" {
			fmt.Fprintf(os.Stderr, ", vs current +%d/-%d (%d pairs)", vsCurrent.wins, vsCurrent.losses, vsCurrent.pairs)
		}
		if v.measured > 0 {
			fmt.Fprintf(os.Stderr, ", %d input (%d cached), %d output tokens (%d trials reporting)", v.usage.Input+v.usage.CacheRead+v.usage.CacheWrite, v.usage.CacheRead, v.usage.Output, v.measured)
		}
		fmt.Fprintln(os.Stderr)
	}
	if errors > 0 {
		return fmt.Errorf("%d incomplete trials", errors)
	}
	return nil
}

type score struct {
	done, pass, errors, hits, pos, falseHits, neg, wins, losses, pairs, measured int
	usage                                                                        core.Usage
}

func (v *score) add(r, base result) {
	if r.Error != "" {
		v.errors++
		return
	}
	v.done++
	if r.Usage != nil {
		v.usage.Add(*r.Usage)
		v.measured++
	}
	if r.Pass {
		v.pass++
	}
	if r.Expected {
		v.pos++
		if r.Triggered {
			v.hits++
		}
	} else {
		v.neg++
		if r.Triggered {
			v.falseHits++
		}
	}
	if base.Error != "" {
		return
	}
	v.pairs++
	if r.Pass && !base.Pass {
		v.wins++
	}
	if !r.Pass && base.Pass {
		v.losses++
	}
}

func trial(ctx context.Context, p core.Provider, id, input string, a arm, r *result) error { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	req := core.Request{Model: id, Thinking: r.Thinking, System: a.system, SessionID: rand.Text(),
		Messages: []core.Message{{Role: core.RoleUser, Blocks: []core.Block{{Type: core.BlockText, Text: input}}}},
		Tools:    []core.ToolSpec{{Name: "read", Description: "Read a file by absolute path.", Schema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`)}}}
	if e, ok := p.(core.RunEnder); ok {
		defer e.EndRun(req.SessionID)
	}
	for range 6 {
		r.Requests++
		reply, err := p.Stream(ctx, req, func(core.Delta) {})
		if err != nil {
			return err
		}
		if reply.Usage != nil {
			if r.Usage == nil {
				r.Usage = new(core.Usage)
			}
			r.Usage.Add(*reply.Usage)
		}
		switch reply.StopReason {
		case core.StopError, core.StopAborted, core.StopLength:
			return fmt.Errorf("incomplete reply: %s", reply.StopReason)
		case core.StopEnd, core.StopToolCalls:
			// Normal stop reasons continue.
		}
		req.Messages = append(req.Messages, reply)
		called := false
		for _, b := range reply.Blocks {
			if b.Type != core.BlockToolCall {
				continue
			}
			called = true
			var arg struct {
				Path string `json:"path"`
			}
			if b.Name != "read" || json.Unmarshal(b.Args, &arg) != nil {
				return fmt.Errorf("invalid tool call: %s", b.Name)
			}
			path := filepath.Clean(arg.Path)
			text, ok := a.files[path]
			if !ok {
				text = "File unavailable"
			} else {
				r.Reads = append(r.Reads, path)
				if path == a.targetPath {
					r.Triggered = true
				}
			}
			req.Messages = append(req.Messages, core.Message{Role: core.RoleTool, ToolName: b.Name, CallID: b.CallID, IsError: !ok, Blocks: []core.Block{{Type: core.BlockText, Text: text}}})
		}
		if !called {
			r.Answer = strings.TrimSpace(reply.Text())
			return nil
		}
	}
	return fmt.Errorf("exceeded six model requests")
}
