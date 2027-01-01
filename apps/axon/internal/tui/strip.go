package tui

import (
	"fmt"
	"hash/fnv"
	"strings"
)

// StripState says how a strip row is marked.
type StripState int

const (
	// StripWorking indicates that the agent is working.
	StripWorking StripState = iota
	// StripNeedsInput indicates that the agent is waiting for input.
	StripNeedsInput
	// StripDone indicates that the agent finished successfully.
	StripDone
	// StripFailed indicates that the agent finished with an error.
	StripFailed
)

// StripAgent is one row of the strip: who (Name), what for (Task), questions
// or failures (Activity), elapsed time, and tokens.
type StripAgent struct {
	Name, Task, Activity    string
	CanDelegate             bool
	Model, Duration, Tokens string
	Depth                   int    // workers sit one level below their lead
	Glyph                   string // the working icon; "" for the resting one
	State                   StripState
}

const stripTitle = "Agents"

const (
	stripLead        = len("  ") + 2 // indent and status glyph
	stripTaskMax     = 36
	stripActivityMax = 30
	stripRoleWidth   = len("Worker") + agentGap
)

// stripNameColors are 256-color codes that read on a dark and a light
// background; a name keeps its color wherever it is shown.
var stripNameColors = [...]string{"168", "74", "172", "71", "134", "37", "167", "104"}

func stripNameStyle(name string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	return "\x1b[38;5;" + stripNameColors[h.Sum32()%uint32(len(stripNameColors))] + "m"
}

func agentRole(canDelegate bool) string {
	if canDelegate {
		return StyleAccent + styleBold + "Lead" + styleReset + "    "
	}
	return styleDim + "Worker" + styleDimOff + "  "
}

func stripWideEnough(width int) bool {
	return width >= stripLead+2+agentGap+2
}

// StripRows draws every lead and as many workers as room allows, one more
// worker per lead in turn, so each lead shows a worker before any shows a
// second. A lead's hidden workers collapse into a summary row. Lead rows are
// never omitted; the caller checks whether the result fits.
func StripRows(agents []StripAgent, width, room int) []string { //nolint:gocognit // legacy state machine kept intact
	if len(agents) == 0 || !stripWideEnough(width) {
		return nil
	}
	shown, summaries := stripSelect(agents, room)
	rows := make([]string, 0, len(shown)+len(summaries))
	for i, a := range shown {
		indentW := 0
		if a.Depth > 0 {
			indentW = 3
		}
		available := width - stripLead - indentW
		if available < 4+agentGap {
			return nil
		}
		name := truncate(escapeAll(a.Name), min(agentNameMax, available-agentGap-2))
		available -= displayWidth(name)
		showRole := available >= stripRoleWidth+agentGap+10
		if showRole {
			available -= stripRoleWidth
		}
		task := escapeAll(a.Task)
		model := escapeAll(ModelLabel(a.Model))
		stats := escapeAll(a.Duration)
		if a.Tokens != "" {
			if stats != "" {
				stats += " · "
			}
			stats += escapeAll(a.Tokens)
		}
		// Leave room for the task before adding optional details.
		reserve := min(displayWidth(task), 12) + agentGap
		if a.State == StripNeedsInput || a.State == StripFailed {
			reserve += agentGap + min(displayWidth(a.Activity), 12)
		}
		if model != "" && available >= reserve+displayWidth(model)+3 {
			available -= displayWidth(model) + 3
		} else {
			model = ""
		}
		if stats != "" && width >= 50 && available >= reserve+displayWidth(stats)+agentGap {
			available -= displayWidth(stats) + agentGap
		} else {
			stats = ""
		}
		glyph, actStyle := a.Glyph, styleDim
		if glyph == "" {
			glyph = "✽"
		}
		nameStyle := stripNameStyle(a.Name)
		glyph = nameStyle + glyph + StyleFgOff
		switch a.State {
		case StripNeedsInput:
			glyph, actStyle = StyleWarn+"✻"+StyleFgOff, StyleWarn
		case StripDone:
			glyph = styleGreenFg + "✓" + StyleFgOff
		case StripFailed:
			glyph, actStyle = StyleError+"✗"+StyleFgOff, StyleError
		case StripWorking:
			// StripWorking keeps the name-styled glyph.
		}
		indent := "  "
		if a.Depth > 0 {
			branch := "└─ "
			if summaries[i] != "" || i+1 < len(shown) && shown[i+1].Depth > 0 {
				branch = "├─ "
			}
			indent += styleDim + branch + styleDimOff
		}
		row := indent + glyph + " "
		if showRole {
			row += agentRole(a.CanDelegate)
		}
		row += nameStyle + styleBold + name + styleReset
		if model != "" {
			row += styleDim + " (" + model + ")" + styleDimOff
		}
		detail := ""
		if a.State == StripNeedsInput || a.State == StripFailed {
			detail = escapeAll(a.Activity)
		}
		if task != "" && available > agentGap {
			w := min(stripTaskMax, available-agentGap)
			if detail != "" && w > 14 {
				w -= 14
			}
			task = truncate(task, w)
			row += spaces(agentGap) + task
			available -= agentGap + displayWidth(task)
		}
		if detail != "" && available > agentGap {
			row += spaces(agentGap) + actStyle + truncate(detail, min(stripActivityMax, available-agentGap)) + styleReset
		}
		if stats != "" {
			row += spaces(agentGap) + styleDim + stats + styleDimOff
		}
		rows = append(rows, row+spaces(width-displayWidth(row)))
		if summaries[i] != "" {
			row := styleDim + truncate("  └─ "+summaries[i], width) + styleReset
			rows = append(rows, row+spaces(width-displayWidth(row)))
		}
	}
	return rows
}

// stripSelect picks the rows to draw within room: every lead, then one
// summary row per lead with workers, then workers one per lead in turn.
// Showing a lead's last hidden worker replaces its summary, so it is free.
// summaries[i] is the row drawn after shown[i], or "".
func stripSelect(agents []StripAgent, room int) (shown []StripAgent, summaries []string) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	type team struct{ start, n, k int } // lead index, workers, workers shown
	var teams []team
	for i := 0; i < len(agents); {
		t := team{start: i}
		for i++; i < len(agents) && agents[i].Depth > 0; i++ {
			t.n++
		}
		teams = append(teams, t)
	}
	budget := room - len(teams)
	summed := make([]bool, len(teams))
	for j, t := range teams {
		if t.n > 0 && budget > 0 {
			summed[j] = true
			budget--
		}
	}
	for grew := true; grew; {
		grew = false
		for j := range teams {
			t := &teams[j]
			if !summed[j] || t.k == t.n {
				continue
			}
			if t.k+1 == t.n {
				t.k++
				grew = true
			} else if budget > 0 {
				t.k++
				budget--
				grew = true
			}
		}
	}
	for j, t := range teams {
		shown = append(shown, agents[t.start:t.start+1+t.k]...)
		summaries = append(summaries, make([]string, 1+t.k)...)
		if summed[j] && t.k < t.n {
			summaries[len(summaries)-1] = stripWorkerSummary(agents[t.start+1+t.k:t.start+1+t.n], t.k > 0)
		}
	}
	return shown, summaries
}

// stripWorkerSummary counts the hidden workers of one lead; more says that
// some of its workers are shown above.
func stripWorkerSummary(workers []StripAgent, more bool) string {
	var counts [4]int
	for _, worker := range workers {
		counts[worker.State]++
	}
	labels := [...]string{"running", "needs input", "done", "failed"}
	var parts []string
	for _, state := range []StripState{StripWorking, StripDone, StripNeedsInput, StripFailed} {
		if n := counts[state]; n > 0 {
			count := fmt.Sprint(n)
			if len(parts) == 0 {
				if more {
					count += " more"
				}
				count += " worker"
				if n != 1 {
					count += "s"
				}
			}
			parts = append(parts, count+" "+labels[state])
		}
	}
	return strings.Join(parts, ", ")
}

func stripFit(n, room int) int {
	if n < 1 || n > room {
		return 0
	}
	return n
}
