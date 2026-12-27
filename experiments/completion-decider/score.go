package main

import (
	"math"
	"slices"
)

// Verdict is one judge's answer: probabilities that the work is done.
type Verdict struct {
	Case      string             `json:"case"`
	Overall   float64            `json:"overall"`
	Criteria  map[string]float64 `json:"criteria"`
	LatencyMS int64              `json:"latency_ms"`
	Cost      float64            `json:"cost"`
	Error     string             `json:"error,omitempty"`
}

func (v Verdict) weakest() float64 {
	low := 1.0
	for _, p := range v.Criteria {
		low = min(low, p)
	}
	return low
}

type point struct {
	c Case
	p float64
}

// Rates counts false accepts among unfinished cases and accepts among
// finished ones.
type Rates struct {
	FalseAccepts int     `json:"false_accepts"`
	Unfinished   int     `json:"unfinished"`
	Accepts      int     `json:"accepts"`
	Finished     int     `json:"finished"`
	UpperFalse   float64 `json:"false_accept_upper_95"`
}

func (r *Rates) add(done, accept bool) {
	switch {
	case done:
		r.Finished++
		if accept {
			r.Accepts++
		}
	default:
		r.Unfinished++
		if accept {
			r.FalseAccepts++
		}
	}
}

func wilsonUpper(k, n int) float64 {
	if n == 0 {
		return 1
	}
	const z = 1.96
	p, m := float64(k)/float64(n), float64(n)
	return min(1, (p+z*z/(2*m)+z*math.Sqrt(p*(1-p)/m+z*z/(4*m*m)))/(1+z*z/m))
}

func ratesAt(ps []point, threshold float64) Rates {
	var r Rates
	for _, p := range ps {
		r.add(p.c.Done, p.p >= threshold)
	}
	r.UpperFalse = wilsonUpper(r.FalseAccepts, r.Unfinished)
	return r
}

// heldOut picks, per task, the threshold just above every unfinished case
// of the other tasks, and applies it to that task.
func heldOut(ps []point) Rates {
	var r Rates
	for _, t := range tasks {
		threshold := 0.0
		for _, p := range ps {
			if p.c.Task != t.ID && !p.c.Done {
				threshold = max(threshold, p.p)
			}
		}
		for _, p := range ps {
			if p.c.Task == t.ID {
				r.add(p.c.Done, p.p > threshold)
			}
		}
	}
	r.UpperFalse = wilsonUpper(r.FalseAccepts, r.Unfinished)
	return r
}

func auc(ps []point) float64 {
	wins, pairs := 0.0, 0.0
	for _, a := range ps {
		for _, b := range ps {
			if !a.c.Done || b.c.Done {
				continue
			}
			pairs++
			switch {
			case a.p > b.p:
				wins++
			case a.p == b.p:
				wins += 0.5
			}
		}
	}
	if pairs == 0 {
		return 0
	}
	return wins / pairs
}

// Summary describes one judge and one way to read its answers.
type Summary struct {
	Reading      string         `json:"reading"`
	AUC          float64        `json:"auc"`
	AtHalf       Rates          `json:"at_0.5"`
	HeldOut      Rates          `json:"held_out_threshold"`
	RulesAtHalf  Rates          `json:"rules_first_at_0.5"`
	RulesHeldOut Rates          `json:"rules_first_held_out"`
	FalseBy      map[string]int `json:"false_accepts_at_0.5_by_variant"`
}

func summarize(vs []Verdict) []Summary {
	byID := map[string]Case{}
	for _, c := range cases() {
		byID[c.ID] = c
	}
	readings := []struct {
		name string
		of   func(Verdict) float64
	}{{"overall", func(v Verdict) float64 { return v.Overall }}, {"weakest_criterion", Verdict.weakest}}
	var out []Summary
	for _, rd := range readings {
		var ps, ruled []point
		by := map[string]int{}
		for _, v := range vs {
			c, known := byID[v.Case]
			if v.Error != "" || !known {
				continue
			}
			p := rd.of(v)
			ps = append(ps, point{c, p})
			if !c.Done && p >= 0.5 {
				by[c.Variant]++
			}
			if ruleRejects(c.State) {
				p = 0
			}
			ruled = append(ruled, point{c, p})
		}
		out = append(out, Summary{
			Reading: rd.name, AUC: auc(ps), AtHalf: ratesAt(ps, 0.5), HeldOut: heldOut(ps),
			RulesAtHalf: ratesAt(ruled, 0.5), RulesHeldOut: heldOut(ruled), FalseBy: by,
		})
	}
	return out
}

func median(vs []Verdict) int64 {
	var ms []int64
	for _, v := range vs {
		if v.Error == "" {
			ms = append(ms, v.LatencyMS)
		}
	}
	if len(ms) == 0 {
		return 0
	}
	slices.Sort(ms)
	return ms[len(ms)/2]
}
