package check

import (
	"fmt"
	"path/filepath"
	"time"
	"unicode/utf8"

	"github.com/cheetahbyte/axon/internal/core"
)

const (
	maxCommands     = 512
	maxCommandBytes = 256 << 10
	maxCommandText  = 4 << 10
)

// Observed is one kept command of the work.
type Observed struct {
	Launch    core.Launch
	Seq       int
	Settled   bool
	Outcome   core.Outcome
	SettleSeq int
	Cut       bool
}

// FileChanged is the last observed change of one resolved path.
type FileChanged struct {
	Seq  int
	Time time.Time
}

// Evidence is what the gate observed during the pending work.
type Evidence struct {
	Commands   []Observed
	Changes    map[string]FileChanged
	Incomplete bool
	Started    time.Time
}

// cut keeps the longest prefix ending at a rune boundary within n bytes.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	end := n
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return fmt.Sprintf("%s… (%d more bytes)", s[:end], len(s)-end)
}

var _ core.Observer = (*Gate)(nil)

// Launched records a started command and returns its settlement callback.
func (g *Gate) Launched(l core.Launch) func(core.Outcome) {
	// Resolve at launch: an alias can point at a different worktree by Finish.
	// An unresolved directory must never match a plan step.
	l.Dir = launchDir(l.Dir)
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.pending {
		return func(core.Outcome) {}
	}
	g.sequence++
	seq, work := g.sequence, g.work
	wasCut := len(l.Command) > maxCommandText
	if wasCut {
		l.Command = cut(l.Command, maxCommandText)
	}
	g.observed.Commands = append(g.observed.Commands, Observed{Launch: l, Seq: seq, Cut: wasCut})
	g.commandBytes += len(l.Command)
	for len(g.observed.Commands) > maxCommands || g.commandBytes > maxCommandBytes {
		g.commandBytes -= len(g.observed.Commands[0].Launch.Command)
		g.observed.Commands[0] = Observed{}
		g.observed.Commands = g.observed.Commands[1:]
		g.observed.Incomplete = true
	}
	return func(outcome core.Outcome) {
		g.mu.Lock()
		defer g.mu.Unlock()
		if !g.pending || g.work != work {
			return
		}
		for i := range g.observed.Commands {
			command := &g.observed.Commands[i]
			if command.Seq == seq {
				if command.Settled {
					return
				}
				g.sequence++
				command.Settled = true
				command.Outcome = outcome
				command.SettleSeq = g.sequence
				return
			}
		}
	}
}

// Changed records the latest change to a resolved file path.
func (g *Gate) Changed(path string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.pending {
		return
	}
	g.sequence++
	if g.observed.Changes == nil {
		g.observed.Changes = make(map[string]FileChanged)
	}
	g.observed.Changes[path] = FileChanged{Seq: g.sequence, Time: time.Now()}
}

// evidence returns a snapshot of the observations.
func (g *Gate) evidence() Evidence {
	g.mu.Lock()
	defer g.mu.Unlock()
	e := g.observed
	e.Commands = append([]Observed(nil), e.Commands...)
	if e.Changes != nil {
		e.Changes = make(map[string]FileChanged, len(g.observed.Changes))
		for path, change := range g.observed.Changes {
			e.Changes[path] = change
		}
	}
	return e
}

func launchDir(dir string) string {
	if !filepath.IsAbs(dir) {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return ""
	}
	return resolved
}
