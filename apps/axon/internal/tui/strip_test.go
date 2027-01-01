package tui

import (
	"fmt"
	"strings"
	"testing"
)

func BenchmarkStripRows8(b *testing.B) {
	agents := []StripAgent{
		{Name: "Calm Quill", Task: "Review the diff", Activity: "Read(strip.go)"},
		{Name: "Basil", Task: "Check layout", Activity: "Thinking…", Depth: 1},
		{Name: "Mochi", CanDelegate: true, Task: "Audit test coverage", Activity: "asks: Which tests?", State: StripNeedsInput},
		{Name: "Nori", Task: "Check wide text", Activity: "Read(表示.go)", Depth: 1},
		{Name: "Bolt", Task: "Inspect the renderer", Activity: "Grep(displayWidth)"},
		{Name: "Oolong", Task: "Check alignment", Activity: "done", State: StripDone, Depth: 1},
		{Name: "Fig", Task: "Read the spec", Activity: "Thinking…"},
		{Name: "Pixel", Task: "Inspect the frame", Activity: "Read(frame.go)", Depth: 1},
	}
	for i := range agents {
		agents[i].Duration, agents[i].Tokens = "42s", "1.5k tokens"
	}
	b.ReportAllocs()
	for b.Loop() {
		StripRows(agents, 120, len(agents))
	}
}

func TestStripRows(t *testing.T) {
	agents := []StripAgent{
		{Name: "Mochi", CanDelegate: true, Task: "Review the diff", Activity: "asks: Which file?", State: StripNeedsInput},
		{Name: "Bolt", Task: "Read the docs", Activity: "Read(a.go)", Glyph: "✶"},
		{Name: "Fig", Task: "Run the tests", Activity: "done in 49s · 5 tools", State: StripDone},
		{Name: "Nori", Task: "Fetch", Activity: "failed: no route", State: StripFailed},
	}
	raw := StripRows(agents, 80, len(agents))
	got := plainAll(raw)
	want := []string{
		"  ✻ Lead    Mochi  Review the diff  asks: Which file?",
		"  ✶ Worker  Bolt  Read the docs",
		"  ✓ Worker  Fig  Run the tests",
		"  ✗ Worker  Nori  Fetch  failed: no route",
	}
	if len(got) != len(want) {
		t.Fatalf("rows = %q", got)
	}
	for i := range want {
		if strings.TrimRight(got[i], " ") != want[i] || displayWidth(got[i]) != 80 {
			t.Errorf("row %d = %q, want %q", i, got[i], want[i])
		}
	}

	if !strings.Contains(raw[0], StyleWarn+"✻") || !strings.Contains(raw[2], styleGreenFg+"✓") || !strings.Contains(raw[3], StyleError+"✗") {
		t.Errorf("state colors missing: %q", raw)
	}
	if a, b := stripNameStyle("Mochi"), stripNameStyle("Mochi"); a != b || !strings.Contains(raw[0], a) {
		t.Error("a name does not keep its color")
	}
	// A narrow strip drops the counters first, then the task.
	if r := plainAll(StripRows(agents[1:2], 50, 1)); strings.Contains(r[0], "tools") || !strings.Contains(r[0], "Read the docs") {
		t.Errorf("at 50: %q", r)
	}
	if r := plainAll(StripRows(agents[1:2], 36, 1)); !strings.Contains(r[0], "Read the docs") || strings.Contains(r[0], "Read(a.go)") {
		t.Errorf("at 36: %q", r)
	}
	if rest := plainAll(StripRows([]StripAgent{{Name: "Bolt", Activity: "x"}}, 40, 1)); !strings.Contains(rest[0], "✽ Worker  Bolt") {
		t.Errorf("no resting icon: %q", rest)
	}
	if stripFit(1, 1) != 1 || stripFit(2, 1) != 0 {
		t.Error("strip must fit all rows, including a single row")
	}
	if StripRows(nil, 60, 0) != nil {
		t.Error("empty roster is visible")
	}
}

func TestStripShowsInlineTimeAndTokensAcrossNesting(t *testing.T) {
	agents := []StripAgent{
		{Name: "Basil", CanDelegate: true, Activity: strings.Repeat("界", 100), Duration: "2s", Tokens: "123k tokens"},
		{Name: "Pine", Depth: 1, Activity: strings.Repeat("界", 100), Duration: "7m 23s", Tokens: "1 token"},
		{Name: "Other", Activity: "Bash(" + strings.Repeat("x", 100) + ")", Duration: "30s", Tokens: "7.1k tokens"},
	}
	for _, width := range []int{100, 120, 240} {
		rows := plainAll(StripRows(agents, width, len(agents)))
		for i, a := range agents {
			if !strings.Contains(rows[i], a.Name+"  "+a.Duration+" · "+a.Tokens) {
				t.Fatalf("missing inline stats: %q", rows[i])
			}
		}
		if !strings.HasPrefix(rows[0], "  ✽ Lead    Basil") || !strings.HasPrefix(rows[1], "  └─ ✽ Worker  Pine") || !strings.HasPrefix(rows[2], "  ✽ Worker  Other") {
			t.Fatalf("incorrect hierarchy: %q", rows)
		}
		if strings.Contains(rows[0], "界") {
			t.Fatalf("activity visible: %q", rows[0])
		}
		for _, row := range rows {
			if displayWidth(row) != width {
				t.Fatalf("width %d: %q", width, row)
			}
		}
	}
}

func TestStripNestedRowsFitNarrowScreens(t *testing.T) {
	agents := []StripAgent{
		{Name: "親", Task: "lead task", Activity: "Thinking…", Duration: "2s", Tokens: "0 tokens"},
		{Name: "子界", Depth: 1, Task: "worker task", Activity: strings.Repeat("界e\u0301", 80), Duration: "7m 23s", Tokens: "7.1k tokens"},
	}
	for width := 1; width <= 120; width++ {
		rows := plainAll(StripRows(agents, width, len(agents)))
		if width >= 19 && len(rows) != 2 {
			t.Fatalf("hidden at width %d", width)
		}
		for _, row := range rows {
			if displayWidth(row) != width {
				t.Fatalf("width %d: %q", width, row)
			}
			if width < 50 && (strings.Contains(row, "tools") || strings.Contains(row, "tokens")) {
				t.Fatalf("counters crowd narrow row at %d: %q", width, row)
			}
		}
	}
}

func TestStripShowsAllLeadsAndCutsWideColumns(t *testing.T) {
	agents := make([]StripAgent, 8)
	for i := range agents {
		agents[i] = StripAgent{Name: "界界界界", Task: strings.Repeat("務", 30), Activity: strings.Repeat("問", 40), Duration: "3m 04s", Tokens: "12k tokens"}
	}
	for w := 1; w <= 120; w++ {
		rows := plainAll(StripRows(agents, w, len(agents)))
		if len(rows) == 0 {
			if w >= 16 {
				t.Fatalf("hidden at %d", w)
			}
			continue
		}
		if len(rows) != len(agents) || !strings.HasPrefix(rows[len(rows)-1], "  ✽") {
			t.Fatalf("w=%d: %q", w, rows)
		}
		for _, r := range rows {
			if displayWidth(r) != w {
				t.Fatalf("w=%d: %q", w, r)
			}
		}
	}
}

func TestFrameStripFitsAndPinsPrompt(t *testing.T) {
	const w = 80
	rows := StripRows(make([]StripAgent, 8), BoxWidth(w, false), 8)
	tr := NewTranscript(100, 1<<20)
	tr.Append("message")
	in := frameInput{w: w, tr: tr, box: box(3), queue: []string{"queue"}, indicator: "indicator", status: "STATUS"}
	sawFit := false
	for h := 8; h <= 32; h++ {
		in.h = h
		in.strip = nil
		base := composeFrame(in)
		in.strip = rows
		got := composeFrame(in)
		fit := stripFit(len(rows), stripRoom(w, h, len(in.box), 1, true)) > 0
		if fit != (base.viewH-got.viewH == len(rows)) || (!fit && got.viewH != base.viewH) || got.boxY != base.boxY || !strings.Contains(plain(got.rows[h-1]), "STATUS") {
			t.Fatalf("h=%d: fit=%v, view=%d base=%d", h, fit, got.viewH, base.viewH)
		}
		if fit {
			sawFit = true
			idx := rowIndex(screenText(got.rows), "indicator")
			if idx < 0 || !strings.Contains(plain(got.rows[idx+1]), "✽") || !strings.Contains(plain(got.rows[got.boxY-1]), "queue") {
				t.Fatalf("h=%d: expected tree after work, queue before prompt", h)
			}
		}
	}
	if !sawFit {
		t.Fatal("box never visible")
	}
	in.menu = NewAgents()
	if strings.Contains(strings.Join(plainAll(composeFrame(in).rows), "\n"), "✽") {
		t.Error("box shown behind panel")
	}
}

func TestStripRemovalKeepsScrolledAnchorAsOutputArrives(t *testing.T) {
	const w = 80
	term := &Terminal{suspended: true}
	term.w.Store(w)
	term.h.Store(12)
	s := NewScreen(term)
	s.EndStart()
	s.SetPrompt(box(1), 1, 0)
	s.SetIndicator("Working")
	s.SetStrip(StripRows([]StripAgent{{Name: "Lead"}}, BoxWidth(w, false), 1))
	s.Commit("one", "two", "three", "four", "five", "six")
	s.Paint()
	s.ScrollRows(-1)
	s.Paint()
	if got := strings.TrimSpace(screenText(s.rows)[0]); got != "three" {
		t.Fatalf("before strip removal: top row = %q, want three", got)
	}

	s.SetStrip(nil)
	s.Paint()
	s.SetLive([]string{"streamed row"})
	s.Paint()
	if got := strings.TrimSpace(screenText(s.rows)[0]); got != "three" {
		t.Errorf("after strip removal and streaming: top row = %q, want three", got)
	}
}

func TestScrollRowsStepsThroughPaintedWrapWithStrip(t *testing.T) {
	const w = 80
	term := &Terminal{suspended: true}
	term.w.Store(w)
	term.h.Store(11)
	s := NewScreen(term)
	s.EndStart()
	s.SetPrompt(box(1), 1, 0)
	s.SetIndicator("Working")
	iw := BoxWidth(w, false)
	s.SetStrip(StripRows([]StripAgent{{Name: "Lead"}}, iw, 1))
	first, second := strings.Repeat("a", iw), strings.Repeat("b", iw)
	s.Commit("previous line", first+second+"cccc")
	s.Paint()
	if got := strings.TrimSpace(screenText(s.rows)[0]); got != second {
		t.Fatalf("before scroll: top row = %q, want %q", got, second)
	}

	s.ScrollRows(-1)
	s.Paint()
	if got := strings.TrimSpace(screenText(s.rows)[0]); got != first {
		t.Errorf("after one row up: top row = %q, want %q", got, first)
	}
}

func TestStripShowsEveryLeadWithWorkerSummary(t *testing.T) {
	names := []string{"Basil", "Olive", "Pepper", "Fig", "Bean", "Nori"}
	var agents []StripAgent
	for _, name := range names {
		agents = append(agents, StripAgent{Name: name, CanDelegate: true},
			StripAgent{Name: "Miso", Depth: 1},
			StripAgent{Name: "Kiwi", Depth: 1, State: StripDone})
	}
	rows := plainAll(StripRows(agents, 100, 2*len(names)))
	if len(rows) != 2*len(names) {
		t.Fatalf("rows = %q", rows)
	}
	for i, name := range names {
		lead, summary := strings.TrimRight(rows[2*i], " "), strings.TrimRight(rows[2*i+1], " ")
		prefix, indent := "  ✽ ", "  └─ "
		if !strings.HasPrefix(lead, prefix+"Lead    "+name) {
			t.Fatalf("missing lead %s: %q", name, rows)
		}
		if summary != indent+"1 worker running, 1 done" {
			t.Fatalf("incorrect worker summary for %s: %q", name, summary)
		}
	}
}

func TestStripWorkerSummaryCountsStates(t *testing.T) {
	for _, tc := range []struct {
		name   string
		states []StripState
		want   string
	}{
		{"running and done", []StripState{StripWorking, StripWorking, StripDone}, "2 workers running, 1 done"},
		{"all done", []StripState{StripDone, StripDone}, "2 workers done"},
		{"needs input", []StripState{StripNeedsInput}, "1 worker needs input"},
		{"failed", []StripState{StripFailed}, "1 worker failed"},
		{"all states", []StripState{StripWorking, StripDone, StripNeedsInput, StripFailed}, "1 worker running, 1 done, 1 needs input, 1 failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agents := []StripAgent{{Name: "Lead"}}
			for _, state := range tc.states {
				agents = append(agents, StripAgent{Name: "Worker", Depth: 1, State: state})
			}
			if got := stripWorkerSummary(agents[1:], false); got != tc.want {
				t.Fatalf("summary = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestStripShowsIndividualWorkersWhenTheyFit(t *testing.T) {
	agents := []StripAgent{
		{Name: "Calm Quill", Task: "Lead task"},
		{Name: "Brisk Miso", Depth: 1, Activity: "Thinking…"},
		{Name: "Quiet Bolt", Depth: 1, Activity: "Bash(go test)"},
		{Name: "Sunny Kiwi", Depth: 1, State: StripDone, Activity: "done"},
		{Name: "Gentle Fig", Task: "Other lead"},
	}
	rows := plainAll(StripRows(agents, 160, len(agents)))
	if len(rows) != len(agents) {
		t.Fatalf("workers collapsed despite available room: %q", rows)
	}
	for i, agent := range agents {
		if !strings.Contains(rows[i], agent.Name) {
			t.Fatalf("missing agent %s: %q", agent.Name, rows)
		}
	}
	for i, prefix := range []string{"  ✽", "  ├─ ✽", "  ├─ ✽", "  └─ ✓", "  ✽"} {
		if !strings.HasPrefix(rows[i], prefix) {
			t.Fatalf("incorrect hierarchy at row %d: %q", i, rows)
		}
	}
}

func TestStripKeepsStatsBesideTasks(t *testing.T) {
	agents := []StripAgent{{Name: "Calm Quill", Task: "Review", Tokens: "1k tokens"}, {Name: "Fig", Depth: 1, Task: "Run tests", Tokens: "14k tokens"}}
	for _, width := range []int{80, 160, 400} {
		rows := plainAll(StripRows(agents, width, len(agents)))
		if !strings.Contains(rows[1], "Fig  Run tests  14k tokens") || !strings.Contains(rows[0], "Review  1k tokens") {
			t.Fatalf("width %d: %q", width, rows)
		}
	}
}

func TestFrameStripAdaptsWorkersToAvailableHeight(t *testing.T) {
	agents := []StripAgent{
		{Name: "Calm Quill"},
		{Name: "Brisk Miso", Depth: 1},
		{Name: "Quiet Bolt", Depth: 1},
		{Name: "Sunny Kiwi", Depth: 1, State: StripDone},
		{Name: "Gentle Fig"},
	}
	const width = 120
	in := frameInput{w: width, tr: NewTranscript(100, 1<<20), box: box(3), indicator: "Working", status: "STATUS"}
	var sawCompact, sawExpanded bool
	for height := 10; height <= 30; height++ {
		in.h = height
		room := stripRoom(width, height, len(in.box), 0, true)
		if room < 3 {
			continue
		}
		in.strip = StripRows(agents, BoxWidth(width, false), room)
		text := strings.Join(screenText(composeFrame(in).rows), "\n")
		for _, lead := range []string{"Calm Quill", "Gentle Fig"} {
			if !strings.Contains(text, lead) {
				t.Fatalf("height %d: missing lead %s: %q", height, lead, text)
			}
		}
		expanded := room >= len(agents)
		if strings.Contains(text, "Quiet Bolt") != expanded || strings.Contains(text, "running, 1 done") == expanded {
			t.Fatalf("height %d, room %d: incorrect worker expansion: %q", height, room, text)
		}
		sawExpanded = sawExpanded || expanded
		sawCompact = sawCompact || !expanded
	}
	if !sawCompact || !sawExpanded {
		t.Fatal("did not exercise both compact and expanded layouts")
	}
}

// threeTeams is three leads with three workers each.
func threeTeams() []StripAgent {
	var agents []StripAgent
	for _, lead := range []string{"Basil", "Olive", "Pepper"} {
		agents = append(agents, StripAgent{Name: lead, CanDelegate: true},
			StripAgent{Name: lead + "1", Depth: 1},
			StripAgent{Name: lead + "2", Depth: 1, State: StripDone},
			StripAgent{Name: lead + "3", Depth: 1})
	}
	return agents
}

func TestStripShowsOneWorkerPerLeadBeforeExtras(t *testing.T) {
	// 3 leads, then one worker and a summary row for each.
	rows := plainAll(StripRows(threeTeams(), 100, 9))
	want := []string{
		"  ✽ Lead    Basil",
		"  ├─ ✽ Worker  Basil1",
		"  └─ 1 more worker running, 1 done",
		"  ✽ Lead    Olive",
		"  ├─ ✽ Worker  Olive1",
		"  └─ 1 more worker running, 1 done",
		"  ✽ Lead    Pepper",
		"  ├─ ✽ Worker  Pepper1",
		"  └─ 1 more worker running, 1 done",
	}
	if len(rows) != len(want) {
		t.Fatalf("rows = %q", rows)
	}
	for i := range want {
		if got := strings.TrimRight(rows[i], " "); got != want[i] {
			t.Fatalf("row %d = %q, want %q", i, got, want[i])
		}
	}
	// One more row goes to the first lead.
	rows = plainAll(StripRows(threeTeams(), 100, 10))
	if len(rows) != 10 || !strings.Contains(rows[2], "Basil2") || strings.Contains(strings.Join(rows, "\n"), "Olive2") {
		t.Fatalf("extra row not given to the first lead: %q", rows)
	}
}

func TestStripNeverExceedsRoomThatFitsTheLeads(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	agents := threeTeams()
	for room := 3; room <= len(agents)+2; room++ {
		rows := plainAll(StripRows(agents, 100, room))
		text := strings.Join(rows, "\n")
		if len(rows) > room {
			t.Fatalf("room %d: %d rows: %q", room, len(rows), rows)
		}
		for _, lead := range []string{"Basil", "Olive", "Pepper"} {
			if !strings.Contains(text, "Lead    "+lead) {
				t.Fatalf("room %d: missing lead %s: %q", room, lead, rows)
			}
		}
		if room < 6 {
			continue
		}
		// Each lead's workers are shown or counted in its summary.
		workers := map[string]int{}
		lead := ""
		for _, row := range rows {
			fields := strings.Fields(row)
			switch {
			case strings.HasPrefix(row, "  ✽"):
				lead = fields[2]
			case !strings.Contains(row, "worker"):
				workers[lead]++
			default:
				for _, part := range strings.Split(row, ",") {
					var n int
					_, _ = fmt.Sscan(strings.TrimLeft(part, " └─"), &n)
					workers[lead] += n
				}
			}
		}
		for _, lead := range []string{"Basil", "Olive", "Pepper"} {
			if workers[lead] != 3 {
				t.Fatalf("room %d: %s accounts for %d of 3 workers: %q", room, lead, workers[lead], rows)
			}
		}
	}
}

func TestStripShowsModelInsteadOfToolCall(t *testing.T) {
	rows := plainAll(StripRows([]StripAgent{{Name: "Calm Quill", Task: "Review", Activity: "Edit(schema.go)", Model: "gpt-6.3-astra", Tokens: "3k tokens"}}, 100, 1))
	if !strings.Contains(rows[0], "Calm Quill (Astra 6.3)  Review  3k tokens") || strings.Contains(rows[0], "Edit(") {
		t.Fatalf("unexpected strip: %q", rows)
	}
}
