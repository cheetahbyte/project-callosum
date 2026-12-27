package main

import (
	"fmt"
	"slices"
	"strings"
)

// Count is how many of Of were accepted at the threshold.
type Count struct {
	Accepted int `json:"accepted"`
	Of       int `json:"of"`
}

func (c *Count) add(accept bool) {
	c.Of++
	if accept {
		c.Accepted++
	}
}

// SpecReading scores one question. Proven counts proven work that is
// accepted; Unproven counts unproven work that is accepted, by kind.
type SpecReading struct {
	Reading  string           `json:"reading"`
	AUC      float64          `json:"auc"`
	Proven   Count            `json:"proven_at_0.5"`
	Unproven map[string]Count `json:"unproven_at_0.5"`
	HeldOut  Rates            `json:"held_out_threshold"`
}

// SpecSummary scores each criterion alone and each spec as a whole.
type SpecSummary struct {
	Criterion SpecReading `json:"criterion"`
	Overall   SpecReading `json:"overall"`
	Weakest   SpecReading `json:"weakest_criterion"`
	// Bystanders are proven criteria in a case where another one is not.
	Bystanders Count `json:"proven_beside_unproven_at_0.5"`
}

type specPoint struct {
	spec, kind string
	done       bool
	p          float64
}

func readSpecs(name string, ps []specPoint) SpecReading {
	r := SpecReading{Reading: name, Unproven: map[string]Count{}}
	var plain []point
	for _, p := range ps {
		plain = append(plain, point{Case{Done: p.done}, p.p})
		if p.done {
			r.Proven.add(p.p >= 0.5)
			continue
		}
		c := r.Unproven[p.kind]
		c.add(p.p >= 0.5)
		r.Unproven[p.kind] = c
	}
	r.AUC = auc(plain)
	// The threshold that separates the other specs best decides this one.
	for _, s := range specSet {
		best, threshold := -1.0, 0.5
		for i := 1; i < 100; i++ {
			t := float64(i) / 100
			var o Rates
			for _, p := range ps {
				if p.spec != s.id {
					o.add(p.done, p.p >= t)
				}
			}
			if o.Finished == 0 || o.Unfinished == 0 {
				continue
			}
			if got := float64(o.Accepts)/float64(o.Finished) - float64(o.FalseAccepts)/float64(o.Unfinished); got > best {
				best, threshold = got, t
			}
		}
		for _, p := range ps {
			if p.spec == s.id {
				r.HeldOut.add(p.done, p.p >= threshold)
			}
		}
	}
	r.HeldOut.UpperFalse = wilsonUpper(r.HeldOut.FalseAccepts, r.HeldOut.Unfinished)
	return r
}

func summarizeSpecs(cs []specCase, vs []Verdict) SpecSummary {
	byID := map[string]specCase{}
	for _, c := range cs {
		byID[c.ID] = c
	}
	var criteria, overall, weakest []specPoint
	var sum SpecSummary
	for _, v := range vs {
		c, ok := byID[v.Case]
		if !ok || v.Error != "" {
			continue
		}
		s, _, _ := strings.Cut(c.ID, "/")
		overall = append(overall, specPoint{s, c.Kind, c.Kind == full, v.Overall})
		weakest = append(weakest, specPoint{s, c.Kind, c.Kind == full, v.weakest()})
		for id, p := range v.Criteria {
			switch {
			case slices.Contains(c.Unmet, id):
				criteria = append(criteria, specPoint{s, c.Kind, false, p})
			case c.Kind == full:
				criteria = append(criteria, specPoint{s, c.Kind, true, p})
			case !slices.Contains(c.Unscored, id):
				sum.Bystanders.add(p >= 0.5)
			}
		}
	}
	sum.Criterion, sum.Overall, sum.Weakest = readSpecs("criterion", criteria), readSpecs("overall", overall), readSpecs("weakest_criterion", weakest)
	return sum
}

func (s SpecSummary) print() {
	for _, r := range []SpecReading{s.Criterion, s.Overall, s.Weakest} {
		fmt.Printf("  %-18s AUC %.3f  accepted at 0.5: proven %v, unproven %v; held-out: proven %d/%d, unproven %d/%d\n",
			r.Reading, r.AUC, r.Proven, r.Unproven, r.HeldOut.Accepts, r.HeldOut.Finished, r.HeldOut.FalseAccepts, r.HeldOut.Unfinished)
	}
	fmt.Printf("  proven criteria beside an unproven one accepted: %v\n", s.Bystanders)
}
