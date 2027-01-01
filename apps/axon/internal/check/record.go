package check

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
)

const (
	StateVerified   = "verified"
	StateStale      = "stale"
	StateFailed     = "failed"
	StateRunning    = "still running"
	StateNoCommand  = "no matching command"
	StateNoFailure  = "no matching failure"
	StateIncomplete = "evidence incomplete"
	StatePresent    = "present"
	StateMissing    = "missing"
)

// inside reports whether path is a descendant of dir (not dir itself).
func inside(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func evidenceDir(repo string) (string, string) {
	root, err := filepath.EvalSymlinks(repo)
	if err != nil {
		return "", "outside docs/evidence"
	}
	path := filepath.Join(root, "docs", "evidence")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "", "docs/evidence directory not found"
	}
	if err != nil {
		return "", "cannot inspect docs/evidence"
	}
	if !info.IsDir() {
		return "", "docs/evidence must be a real directory, not a file or symlink"
	}
	dir, err := filepath.EvalSymlinks(path)
	if err != nil || dir != path {
		return "", "docs/evidence must not resolve through a symlink"
	}
	return dir, ""
}

func latestChange(ev Evidence, repo string, plans []string, evidence string) (FileChanged, string) {
	exempt := make(map[string]bool, len(plans))
	for _, p := range plans {
		exempt[filepath.Join(repo, filepath.FromSlash(p))] = true
	}
	var last FileChanged
	var name string
	for path, c := range ev.Changes {
		if !inside(repo, path) || exempt[path] || evidence != "" && inside(evidence, path) {
			continue
		}
		if c.Seq > last.Seq || c.Seq == last.Seq && c.Time.After(last.Time) {
			last = c
			name, _ = filepath.Rel(repo, path)
		}
	}
	return last, filepath.ToSlash(name)
}

func recordCommand(o Observed) *core.RecordCommand {
	r := &core.RecordCommand{Text: o.Launch.Command, Dir: o.Launch.Dir, Prefix: o.Launch.Prefix, Origin: o.Launch.Origin}
	if o.Settled {
		out := o.Outcome
		r.Outcome = &out
	}
	return r
}

func failure(o Observed) bool {
	return o.Settled && o.Outcome.Kind == core.OutcomeExit && o.Outcome.Code != 0 && o.Outcome.Code != 126 && o.Outcome.Code != 127
}

func classifyRun(s PlanStep, ev Evidence, repo string, change FileChanged, changedPath string) core.RecordStep {
	r := core.RecordStep{Plan: s.Plan, Task: s.Task, Text: s.Text, Kind: s.Kind}
	var match, deciding, hint, elsewhere *Observed
	for i := range ev.Commands {
		o := &ev.Commands[i]
		if !o.Cut && o.Launch.Command == s.Arg {
			if o.Launch.Dir == "" || o.Launch.Dir != repo {
				if elsewhere == nil || o.Seq > elsewhere.Seq {
					elsewhere = o
				}
				continue
			}
			if match == nil || o.Seq > match.Seq {
				match = o
			}
			if s.Kind == KindFails && failure(*o) && (deciding == nil || o.Seq > deciding.Seq) {
				deciding = o
			}
		} else if strings.Contains(o.Launch.Command, s.Arg) && (hint == nil || o.Seq > hint.Seq) {
			hint = o
		}
	}
	if match == nil && elsewhere != nil {
		if elsewhere.Launch.Dir == "" {
			r.Reason = "could not confirm launch at the repository root"
		} else {
			r.Reason = fmt.Sprintf("expected repository root; command launched in %q instead of %q", elsewhere.Launch.Dir, repo)
		}
		hint = nil
	}
	if s.Kind == KindFails {
		if deciding != nil {
			r.State = StateVerified
			r.Command = recordCommand(*deciding)
			return r
		}
		if ev.Incomplete {
			r.State = StateIncomplete
		} else {
			r.State = StateNoFailure
		}
		if match == nil && hint != nil {
			r.Hint = hint.Launch.Command
		}
		return r
	}
	if match == nil {
		if ev.Incomplete {
			r.State = StateIncomplete
		} else {
			r.State = StateNoCommand
		}
		if hint != nil {
			r.Hint = hint.Launch.Command
		}
		return r
	}
	r.Command = recordCommand(*match)
	switch {
	case !match.Settled:
		r.State = StateRunning
	case match.Outcome.Kind != core.OutcomeExit || match.Outcome.Code != 0:
		r.State = StateFailed
	case change.Seq > match.Seq:
		r.State = StateStale
		r.Reason = fmt.Sprintf("%q changed after launch", changedPath)
	default:
		r.State = StateVerified
	}
	return r
}

func classifyCapture(s PlanStep, ev Evidence, repo, dir, dirReason string, lastChange time.Time, changedPath string) core.RecordStep {
	r := core.RecordStep{Plan: s.Plan, Task: s.Task, Text: s.Text, Kind: s.Kind, State: StateMissing}
	if capturePattern(s.Arg) {
		r.Reason = fmt.Sprintf("use one literal path per Capture step; unsupported pattern %q", s.Arg)
		return r
	}
	if dirReason != "" {
		r.Reason = dirReason
		return r
	}
	if !filepath.IsLocal(s.Arg) || !inside(dir, filepath.Join(repo, filepath.FromSlash(s.Arg))) {
		r.Reason = "outside docs/evidence"
		return r
	}
	path, err := filepath.EvalSymlinks(filepath.Join(repo, filepath.FromSlash(s.Arg)))
	if err != nil {
		r.Reason = captureError(s.Arg, err)
		return r
	}
	if !inside(dir, path) {
		r.Reason = "outside docs/evidence"
		return r
	}
	info, err := os.Stat(path)
	if err != nil {
		r.Reason = captureError(s.Arg, err)
		return r
	}
	if !info.Mode().IsRegular() {
		r.Reason = "not a regular file"
		return r
	}
	if info.Size() == 0 {
		r.Reason = "empty"
		return r
	}
	modified := info.ModTime().Truncate(time.Second)
	switch {
	case modified.Before(lastChange.Truncate(time.Second)):
		r.State = StateStale
		r.Reason = fmt.Sprintf("capture predates the edit to %q", changedPath)
	case modified.Before(ev.Started.Truncate(time.Second)):
		r.State = StateStale
		r.Reason = "capture predates this work"
	default:
		r.State = StatePresent
	}
	return r
}

func captureError(path string, err error) string {
	if os.IsNotExist(err) {
		return fmt.Sprintf("not found: %q", path)
	}
	return fmt.Sprintf("cannot inspect %q", path)
}

// Classify states each examined step against observed work.
func Classify(steps []PlanStep, ev Evidence, repo string, plans []string) []core.RecordStep {
	dir, reason := evidenceDir(repo)
	change, name := latestChange(ev, repo, plans, dir)
	result := make([]core.RecordStep, 0, len(steps))
	for _, s := range steps {
		if s.Kind == KindCapture {
			result = append(result, classifyCapture(s, ev, repo, dir, reason, change.Time, name))
		} else {
			result = append(result, classifyRun(s, ev, repo, change, name))
		}
	}
	return result
}

func lacksEvidence(s core.RecordStep) bool {
	return s.State != StateVerified && s.State != StatePresent
}
