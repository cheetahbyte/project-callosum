package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/cheetahbyte/axon/internal/attach"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

func init() {
	commands["attach"] = attachCommand
	usageArgs["attach"] = "[--session <id>] | [--label <name>] -- <command> [args...]"
}

func attachCommand(args []string) int {
	fs := flag.NewFlagSet("attach", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	label := fs.String("label", "", "name shown in the remote status badge")
	sessID := fs.String("session", "", "local session id to attach to")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: axon attach [--session <id> | <id>]")
		fmt.Fprintln(os.Stderr, "       axon attach [--label <name>] -- <command> [args...]")
		fmt.Fprintln(os.Stderr, "  Attach the local terminal interface to a local session host or an `axon rpc` process.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	argv := fs.Args()
	if *sessID != "" || (len(argv) == 1 && !slices.Contains(args, "--")) {
		id := *sessID
		if id == "" {
			id = argv[0]
		}
		cwd, err := os.Getwd()
		if err != nil {
			fmt.Fprintln(os.Stderr, "axon: attach:", err)
			return 1
		}
		return runTerminal(sessionTarget{dir: cwd, resume: id})
	}
	if len(argv) == 0 {
		fs.Usage()
		return 2
	}
	name := strings.TrimSpace(*label)
	if name == "" {
		name = attachLabel(argv)
	}
	return runTerminal(sessionTarget{command: argv, label: name})
}

func (a *attachUI) seedHelloState(st terminalapi.StateResult) {
	a.setHostedAgents(st.Agents)
	if st.Running && st.OperationID != nil {
		a.opID = *st.OperationID
		a.running = true
		a.runStart = time.Now()
		a.startTick()
		if st.Live != nil {
			if st.Live.Thinking != "" {
				a.event(core.Event{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaThinking, Text: st.Live.Thinking}})
			}
			if st.Live.Text != "" {
				a.event(core.Event{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaText, Text: st.Live.Text}})
			}
		}
	}
	if len(st.PendingQuestions) > 0 {
		q := st.PendingQuestions[0]
		a.openQuestion(&q)
	}
}

func attachLabel(argv []string) string {
	base := filepath.Base(argv[0])
	if base == "ssh" {
		skipNext := false
		for _, arg := range argv[1:] {
			if skipNext {
				skipNext = false
				continue
			}
			if strings.HasPrefix(arg, "-") {
				if len(arg) == 2 && strings.ContainsRune("BbcDEeFIiJLlmOopQRSWw", rune(arg[1])) {
					skipNext = true
				}
				continue
			}
			return arg
		}
	}
	return base
}

type attachRPCResult struct {
	err error
	fn  func()
}

type attachUI struct {
	mcpPanel                   *mcpPanel
	reconnect                  *restartScreen
	restartDismissed, draining bool
	endSession                 context.CancelFunc
	target                     sessionTarget
	signalQuit                 bool
	userQuit                   bool
	continued                  <-chan os.Signal
	tasks                      *hostedTaskPanel
	hostedAgentView
	hostedPress pressStamp
	btw         *hostedAside
	hostedKeys
	restartHosted *hostedRestartPlan
	toolGroup     toolGroup
	track         *runTrack        // the operation counted for its summary line
	runSummary    bool             // settings: a summary line ends each operation
	histFailed    *tui.HistoryNeed // the page whose read failed, not asked for again
	userSeq       int              // 1 + the line of the last user message not yet tied to the log
	gitStatus
	buildLabel  string
	hasUpdate   bool // a newer release exists; the start header shows a badge
	term        *tui.Terminal
	screen      *tui.Screen
	editor      *tui.Editor
	md          *tui.Markdown
	width       int
	label       string
	client      terminalSession
	openSession sessionOpener
	state       terminalapi.StateResult
	models      []string
	dupIDs      map[string]bool

	modelDetails      map[string]terminalapi.ModelDetail
	scopedModels      []string
	modelCatalogReady bool
	modelCatalogBusy  bool
	modelChanging     bool

	header       bool
	nerd         bool
	showThinking bool
	mdHighlight  bool
	mdMermaid    bool
	images       *tui.Images // nil when the terminal cannot draw images or images is false
	mdLinks      bool
	segments     []string
	themeAuto    bool
	themeSet     bool
	light        bool
	shade        string

	mdStarted    bool
	mdHasText    bool
	replyBullet  bool
	thinkBullet  bool
	thinkingLine string
	lastBlank    bool
	tools        []*toolBlock
	checking     *core.CheckResult

	opID       string
	running    bool
	compacting bool
	runStart   time.Time
	ticker     *time.Ticker
	tick       <-chan time.Time
	shownSecs  int
	retryAt    time.Time
	retry      string
	task       string
	answer     string // bounded notification preview, only while a run is active
	outcome    tui.Status
	outputToks int
	queued     []core.QueuedMessage
	queueBusy  bool
	queueDraft []core.QueuedMessage // recovered messages that do not fit in the editor yet

	sending     bool                 // a Callosum prompt was sent and its run has not started
	localNext   []core.QueuedMessage // follow-ups that only this terminal holds
	unsentArmed bool                 // leaving was asked to confirm dropping localNext

	picker   *tui.Picker
	pick     func(tui.Item)
	help     *tui.Help
	menu     *tui.Picker
	commands []terminalapi.SlashCommand
	menuTok  tui.CompleteToken

	hostedFiles       hostedFileMenu
	hostedFileResults chan fileResult

	question    *terminalapi.QuestionEvent
	choice      *tui.Choice
	result      *tui.ResultView
	resultSeq   int
	press       *tui.Click
	histLoading bool

	bootKeys      []tui.Key
	ctrlC         bool
	quitting      bool
	painted       time.Time
	eventsDirty   bool
	rpcResults    chan attachRPCResult
	clipResults   chan clipResult
	clipBusy      bool
	attachHint    string
	localHost     bool
	localSettings config.Settings
	switchTo      *hostedSwitch
	nextUI        *attachUI
	clientID      string
	footerSeq     int
	clients       []terminalapi.ClientInfo
	detachedMsg   string

	owned      sessionHost // the runtime this process hosts, if it does
	stopOwned  bool        // leaving stops the owned runtime instead of releasing it
	quitArmed  bool        // a quit was asked to confirm stopping work or other clients
	terminated bool        // SIGTERM: stop every runtime this process hosts
	detaching  bool        // /detach waits for the owned runtime's work
}

func newAttachUI(t *tui.Terminal, st config.Settings, label string) *attachUI {
	a := &attachUI{
		term:         t,
		screen:       tui.NewScreen(t),
		editor:       tui.NewEditor(nil),
		width:        t.Width(),
		label:        label,
		header:       st.Header == nil || *st.Header,
		nerd:         st.Icons == "nerd",
		showThinking: st.ShowThinking == nil || *st.ShowThinking,
		segments:     statusSegments(st.StatusLine),
		gitStatus:    newGitStatus(),
		buildLabel:   buildLabel(),
		lastBlank:    true,
		rpcResults:   make(chan attachRPCResult, 16),
	}
	a.runSummary = st.RunSummary == nil || *st.RunSummary
	a.mdHighlight = st.Highlight == nil || *st.Highlight
	a.mdMermaid = st.Mermaid == nil || *st.Mermaid
	a.mdLinks = st.Links == nil || *st.Links
	a.md = tui.NewMarkdown(a.mdWidth())
	a.md.SetHighlight(a.mdHighlight)
	a.md.SetMermaid(a.mdMermaid)
	a.md.SetMarks(true)
	a.md.SetLinks(a.mdLinks)
	if t != nil && (st.Images == nil || *st.Images) && tui.GraphicsTerminal(os.Getenv) {
		cw, ch := t.CellSize()
		a.images = tui.NewImages(t.WriteRaw, cw, ch)
		a.md.SetImages(a.images)
	}
	tui.SetAccent(st.Accent)
	a.setTheme(st.Theme)
	if a.themeAuto {
		t.QueryBackground()
		t.SubscribeThemeChanges()
	}
	return a
}

func (a *attachUI) boxWidth() int  { return tui.BoxWidth(a.width, a.screen.Start()) }
func (a *attachUI) inner() int     { return tui.BoxWidth(a.width, false) }
func (a *attachUI) callWidth() int { return a.inner() - 1 }
func (a *attachUI) mdWidth() int   { return max(1, a.inner()-replyIndent) }

func (a *attachUI) bootKey(k tui.Key) bool {
	if k.Background != nil || k.Theme != 0 {
		return a.applyBackground(k)
	}
	if k.Focus {
		return false
	}
	if len(a.bootKeys) == 0 && bootTyping(k, a.editor.Text() == "") {
		a.editor.Handle(k)
		return true
	}
	a.bootKeys = append(a.bootKeys, k)
	return false
}

func (a *attachUI) applyBackground(k tui.Key) bool {
	if !a.themeAuto {
		return false
	}
	var light bool
	switch k.Theme {
	case tui.ThemeDark, tui.ThemeLight:
		a.themeSet = true
		light = k.Theme == tui.ThemeLight
	default:
		if a.themeSet || k.Background == nil {
			return false
		}
		light = k.Background.IsLight()
	}
	if a.shade != "" && a.light == light {
		return false
	}
	a.light, a.shade = light, tui.Shade(light)
	a.screen.SetUserShade(a.shade)
	return true
}

func (a *attachUI) loop(keys <-chan tui.Key, sigs <-chan os.Signal) int { //nolint:gocognit // legacy state machine kept intact
	if a.localHost {
		a.startHostedKeys()
		a.refreshHostedRuntime()

		defer a.stopHostedKeys()
		defer a.closeHostedBtw()
		defer a.resetHostedFiles()
	}
	a.refreshGit()
	a.refreshFooter()
	defer func() {
		if a.gitCancel != nil {
			a.gitCancel()
		}
	}()
	// The user may have typed a slash before hello returned the catalog.
	a.updateCommands(tui.Key{})
	a.drawAll()
	a.screen.Paint()

	// Preload the model catalog and recent transcript history in the background.
	a.loadModelCatalog(false)
	a.loadHistoryTail()

	var updates <-chan bool
	if a.header && a.screen.Start() && a.localHost {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		result := make(chan bool, 1)
		updates = result
		go func() { defer cancel(); result <- checkUpdate(ctx) }()
	}
	defer a.closeRestart()
	notes := a.client.Notifications()
	// Startup and streaming both allocate temporary rendering and RPC buffers.
	// A hub in this process already releases the shared heap.
	clientOnly := !a.inProcess()
	releasePending := clientOnly
	for {
		if a.running {
			releasePending = clientOnly
		} else if releasePending && !a.histLoading && !a.modelCatalogBusy && len(notes) == 0 {
			debug.FreeOSMemory()
			releasePending = false
		}
		if a.quitting {
			return 0
		}
		if a.switchTo != nil && !a.hostedExternalActive() {
			if a.switchSession(keys, sigs) {
				return 0
			}
			a.drawAll()
			a.screen.Paint()
		}
		if !a.hostedExternalActive() && a.replayBootKey() {
			a.paint(len(a.bootKeys) > 0 || len(notes) > 0 || len(keys) > 0)
			a.maybeLoadHistory()
			continue
		}
		clipResults := a.clipResults
		if a.hostedExternalActive() {
			clipResults = nil
		}
		select {
		case r := <-a.hostedExternalResults:
			a.finishHostedExternal(r)
		case k, ok := <-keys:
			if !ok {
				// The terminal is gone; a runtime of this process outlives it.
				return 0
			}
			a.key(k)
		case n, ok := <-notes:
			if !ok {
				notes = nil
				if a.rejoinOwned() {
					continue
				}
				a.handleDisconnect()
				return 0
			}
			a.notify(n)
			a.detachIfSettled()
		case r := <-a.rpcResults:
			if r.err != nil {
				a.notice(tui.StyleError, r.err.Error())
				a.drawAll()
			} else if r.fn != nil {
				r.fn()
			}
		case r := <-a.gitResults:
			if r.seq == a.gitSeq && r.text != a.gitChanges {
				a.gitChanges = r.text
				a.drawStatus()
			}
		case r := <-a.prResults:
			if r.seq == a.gitSeq {
				a.prCheckedAt = time.Now()
				a.pr = r.pr
				a.drawStatus()
			}
		case r := <-a.hostedFileResults:
			if a.hostedFilesDone(r) {
				a.drawAll()
			}
		case r := <-clipResults:
			a.clipBusy = false
			err := r.err
			if err == nil {
				err = a.editor.AddAttachment(r.img)
			}
			a.attachHint = ""
			switch {
			case errors.Is(err, attach.ErrNoImage):
				a.attachHint = "No image on the clipboard"
			case err != nil:
				a.attachHint = sentence(err.Error())
			}
			a.drawAll()
		case <-a.reconnect.frames():
		case <-a.tick:
			a.drawHostedAgents()
			a.drawIndicator()
			if secs := int(time.Since(a.runStart).Seconds()); secs != a.shownSecs {
				a.shownSecs = secs
				a.drawStatus()
			}
		case <-a.term.Resized():
			if a.localHost {
				a.hostedSelection(tui.Key{}, &a.hostedPress)
			}
			a.width = a.term.Width()
			a.md.SetWidth(a.mdWidth())
			a.screen.DropHistoryPages()
			a.drawAll()
			a.screen.Invalidate()
		case a.hasUpdate = <-updates:
			updates = nil
			a.drawAll()
		case <-a.continued:
			a.reportResume(true)
		case sig := <-sigs:
			if sig == syscall.SIGINT {
				a.key(tui.Key{Name: "ctrl+c"})
				if a.quitting {
					a.signalQuit = true
				}
			} else {
				a.signalQuit = true
				a.quitting = true
				// A lost terminal (SIGHUP) releases the session; SIGTERM stops it.
				a.terminated = sig == syscall.SIGTERM
				a.stopOwned = a.terminated
			}
		}
		if a.quitting {
			return 0
		}
		a.paint(len(notes) > 0 || len(keys) > 0)
		a.maybeLoadHistory()
	}
}

func (a *attachUI) handleDisconnect() {
	a.stopTick()
	a.endStream()
	a.flushTools()
	a.term.Close()
	if err := a.client.Err(); err != nil && !errors.Is(err, io.EOF) {
		fmt.Fprintln(os.Stderr, "axon: remote disconnected:", err)
	} else {
		fmt.Fprintln(os.Stderr, "axon: remote session closed.")
	}
}

func (a *attachUI) doRPC(fn func(ctx context.Context) (func(), error)) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cb, err := fn(ctx)
		select {
		case a.rpcResults <- attachRPCResult{err: err, fn: cb}:
		case <-a.client.Done():
		}
	}()
}

func (a *attachUI) notify(n terminalapi.Notification) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	if n.ApplyReply != nil {
		n.ApplyReply()
		return
	}
	switch n.Type {
	case "operation_started":
		a.opID = n.OpStarted.OperationID
		a.running, a.sending = true, false
		a.compacting = n.OpStarted.Kind == "compact"
		a.runStart = time.Now()
		a.shownSecs = 0
		a.outputToks = 0
		a.beginRun()
		a.answer = ""
		if a.choice == nil {
			a.startTick()
		}
		a.eventsDirty = true
	case "provider_wait":
		if a.opID == n.OperationID {
			a.draining = n.Waiting
		}
	case "operation_finished":
		a.closeRestart()
		a.draining, a.restartDismissed = false, false
		a.running, a.compacting, a.opID = false, false, ""
		a.stopTick()
		a.drawHostedAgents()
		a.retry, a.retryAt = "", time.Time{}
		a.endStream()
		a.flushTools()
		f := n.OpFinished
		switch f.Outcome {
		case "aborted":
			a.notice(tui.StyleDim, "Operation aborted.")
			a.outcome = tui.Status{}
		case "failed":
			msg := "operation failed"
			if f.Error != nil && f.Error.Message != "" {
				msg = f.Error.Message
			}
			a.notice(tui.StyleError, "Error: "+msg)
			a.outcome = tui.Status{State: "error", Msg: msg}
		default:
			a.outcome = runOutcome(nil, a.answer)
		}
		a.endRun(f.Outcome)
		a.answer = ""
		back := undeliveredQueued(a.queued, f.UndeliveredRequestIDs)
		a.queued = nil
		a.settleFollowUps(f.Outcome == "completed", back)
		a.refreshGit()
		a.refreshFooter()
		a.reportResume(false)
		a.refreshHostedRuntime()
		a.drawAll()
	case "question":
		a.openQuestion(n.Question)
		a.drawAll()
	case "question_closed":
		if a.question != nil && a.question.QuestionID == n.QuestionClosed.QuestionID {
			a.closeQuestion()
			a.drawAll()
		}
	case "clients_changed":
		a.clients = n.Clients
		a.drawPrompt()
		a.drawStatus()
	case "runtime_changed":
		previous := a.state
		a.applyRuntime(n.Runtime)
		if previous.MCPEnabled != a.state.MCPEnabled || previous.MCPConnected != a.state.MCPConnected {
			a.mcpStateChanged()
		}
		if previous.RunningJobs != a.state.RunningJobs && a.tasks != nil {
			a.refreshHostedTasks()
		}
	case "agents_changed":
		a.agentSnapshot, a.agentReceived, a.agentKnown = n.Agents, time.Now(), true
		a.drawAll()
	case "state_changed":
		if sc := n.StateChanged; sc != nil {
			a.state.Model = sc.Model
			a.state.Thinking = sc.Thinking
			a.state.Levels = sc.Levels
			if a.target.callosum {
				a.state.Levels = a.modelDetails[sc.Model].Levels
			}
			a.state.ReadOnly = sc.ReadOnly
			if sc.Cwd != "" && sc.Cwd != a.state.Cwd {
				if a.state.SessionCwd == "" {
					a.state.SessionCwd = a.state.Cwd
				}
				a.resetHostedFiles()
				a.state.Cwd = sc.Cwd
				if a.state.Cwd == a.state.SessionCwd {
					a.state.SessionCwd = ""
				}
				a.refreshGit()
			}
			a.drawPrompt()
			a.drawStatus()
		}
	case "detached":
		if n.Detached != nil && n.Detached.Reason == "takeover" {
			a.detachedMsg = "session taken over by another client."
			if a.owned != nil {
				a.detachedMsg = "session taken over by another client; this process still hosts it."
			}
		} else {
			a.detachedMsg = "detached from session."
		}
		a.quitting = true
	case "event":
		if n.Source == "root" && n.Event != nil {
			a.event(*n.Event)
		}
	}
}

func (a *attachUI) event(e core.Event) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	if a.reconnect != nil {
		a.restartEvent(e.Kind, time.Now())
	}
	a.observeRun(e)
	switch e.Kind {
	case core.EvDelta:
		a.retry, a.retryAt = "", time.Time{}
		switch e.Delta.Kind {
		case core.DeltaThinking:
			if a.showThinking {
				a.writeThinking(e.Delta.Text)
			}
		case core.DeltaText:
			a.endThinking()
			if !a.mdHasText && strings.TrimSpace(e.Delta.Text) != "" {
				a.gap()
				a.mdHasText = true
			}
			a.mdStarted = true
			a.images.SetDir(a.state.Cwd)
			a.commit(a.reply(a.md.Write(e.Delta.Text))...)
		case core.DeltaToolCall, core.DeltaNotice:
			// Tool calls and notices are not shown in the live reply.
		}
	case core.EvAssistant:
		a.answer = runAnswer(e.Message)
		if e.Message != nil && e.Message.Usage != nil {
			a.outputToks += e.Message.Usage.Output
			a.state.Usage.Add(*e.Message.Usage)
		}
		a.endStream()
	case core.EvDelivered:
		a.endStream()
		if e.Queued != nil {
			a.queued = removeQueued(a.queued, e.Queued.RequestID)
			a.commitUser(*e.Queued)
		}
		a.markEntry(e.Offset)
	case core.EventKind("committed"):
		// Prompts from another attached peer (e.g. Cortex) arrive with RequestID == 0.
		a.endStream()
		if e.Queued != nil && e.Queued.RequestID == 0 {
			a.commitUser(*e.Queued)
		}
		a.markEntry(e.Offset)
	case core.EvToolStart:
		a.endStream()
		a.toolStart(e)
	case core.EvToolEnd:
		a.toolEnd(e)
		if e.Call != nil && (e.Call.Name == "Agent" || e.Call.Name == "get_subagent_result") {
			a.refreshHostedRuntime()
		}
	case core.EvCheckStart:
		a.endStream()
		a.checking = e.Check
	case core.EvRunRecord:
		a.endStream()
		a.runRecord(e.Record)
	case core.EvCheckEnd:
		a.endStream()
		a.checkEnd(e.Check)
	case core.EvRetry:
		a.endStream()
		a.retry, a.retryAt = "retrying", time.Now().Add(e.Delay)
		a.notice(tui.StyleWarn, e.Text)
	case core.EvNotice:
		// The live result call already shows which agent is being awaited.
		if strings.HasPrefix(e.Text, "Waiting for agent ") {
			for _, tool := range a.tools {
				if tool.call.Name == "get_subagent_result" {
					return
				}
			}
		}
		if strings.HasPrefix(e.Text, `Agent "`) {
			a.refreshHostedRuntime()
		}
		a.endStream()
		a.notice(tui.StyleDim, e.Text)
	case core.EvRunStart, core.EvRunEnd:
		// Run start and end events need no rendering of their own.
	}
	a.eventsDirty = true
}

func (a *attachUI) key(k tui.Key) { //nolint:gocognit // legacy state machine kept intact
	if a.restartKey(k) {
		return
	}
	if a.localHost && a.hostedExternalActive() {
		// Cooked terminal signals such as Ctrl+C belong to the child.
		return
	}
	if k.Background != nil || k.Theme != 0 {
		if a.applyBackground(k) {
			a.drawAll()
		}
		return
	}
	if k.Focus {
		a.refreshGit()
		a.drawStatus()
		return
	}
	a.outcome = tui.Status{}
	if a.localHost && a.hostedSelection(k, &a.hostedPress) {
		return
	}
	if k.Click != nil {
		a.click(*k.Click)
		return
	}
	if a.help != nil {
		a.help = nil
		a.drawAll()
		return
	}
	if a.result != nil && a.resultKey(k) {
		return
	}
	if k.Name == "ctrl+o" && !k.Alt {
		a.ctrlC = false
		a.screen.ToggleDetail()
		a.drawAll()
		return
	}
	if a.mcpPanel != nil && a.choice == nil && a.picker == nil {
		a.mcpKey(k)
		return
	}
	if a.tasks != nil && a.choice == nil && a.picker == nil {
		a.hostedTasksKey(k)
		return
	}
	if a.choice == nil && a.picker == nil && a.hostedAgentsKey(k) {
		return
	}
	if a.hostedBtwKey(k) {
		return
	}
	if a.scrollKey(k) {
		return
	}
	if a.choice != nil {
		a.questionKey(k)
		return
	}
	if a.picker != nil {
		item, done := a.picker.Handle(k)
		if done {
			pick := a.pick
			a.picker, a.pick = nil, nil
			if item != nil {
				pick(*item)
			}
		}
		a.drawAll()
		return
	}
	if a.searchKey(k) {
		return
	}
	if a.commandKey(k) {
		a.drawAll()
		return
	}
	if k.Name != "ctrl+c" {
		a.ctrlC = false
	}
	switch {
	case a.running && (k.Name == "esc" || k.Name == "ctrl+c"):
		op := a.opID
		a.doRPC(func(ctx context.Context) (func(), error) {
			return nil, a.client.Abort(ctx, op)
		})
		return
	case k.Name == "ctrl+c":
		switch {
		case a.editor.Text() != "" || a.editor.HasAttachments():
			a.menu = nil
			a.editor.SetText("")
			a.editor.ClearAttachments()
		case a.ctrlC:
			a.requestQuit()
		default:
			a.ctrlC = true
		}
		a.drawAll()
		return
	case k.Name == "ctrl+d" && a.editor.Text() == "":
		a.requestQuit()
		a.drawAll()
		return
	}
	if k.Rune == '?' && k.Name == "" && !k.Alt && a.editor.Text() == "" && !a.editor.HasAttachments() {
		a.resetHostedFiles()
		a.help = tui.NewHelp(a.helpKeys())
		a.drawAll()
		return
	}
	a.updateHostedMediaHint(k)
	if a.attachKey(k) {
		a.drawAll()
		return
	}
	if k.Name == "up" && k.Alt && a.editHostedQueue() {
		return
	}
	draft := a.editor.Text() != "" || a.editor.HasAttachments()
	if k.Name == "ctrl+e" && !k.Alt && (!draft || !a.localHost && !a.target.callosum) {
		if a.localHost {
			a.loadHostedRunOn(false)
			a.drawAll()
		} else if a.quitting = a.confirmUnsent(); !a.quitting {
			a.drawAll()
		}
		return
	}
	if a.localHost && k.Name == "ctrl+g" && !k.Alt {
		a.openHostedEditor()
		a.drawAll()
		return
	}
	if !k.Alt && (k.Name == "ctrl+p" || k.Name == "shift+tab") {
		if k.Name == "ctrl+p" {
			a.cycleModel()
		} else {
			a.cycleThinking()
		}
		a.drawAll()
		return
	}
	if text, ok := a.editor.Handle(k); ok {
		a.menu = nil
		a.submit(text, submitModeFor(a.running || a.sending, k))
	} else {
		a.updateCommands(k)
	}
	a.drawAll()
}

func (a *attachUI) scrollKey(k tui.Key) bool {
	if a.picker != nil && (k.Name == "pageup" || k.Name == "pagedown") {
		return false
	}
	switch k.Name {
	case "wheelup":
		a.screen.ScrollRows(-wheelRows)
	case "wheeldown":
		a.screen.ScrollRows(wheelRows)
	case "pageup":
		a.screen.ScrollPage(-1)
	case "pagedown":
		a.screen.ScrollPage(1)
	case "shift+up", "ctrl+up":
		a.screen.ScrollRows(-1)
	case "shift+down", "ctrl+down":
		a.screen.ScrollRows(1)
	case "ctrl+home":
		a.screen.ScrollTop()
	case "ctrl+end":
		a.screen.ScrollBottom()
	case "home", "end":
		if a.editor.Text() != "" || a.picker != nil || a.choice != nil || a.screen.Searching() {
			return false
		}
		if k.Name == "home" {
			a.screen.ScrollTop()
		} else {
			a.screen.ScrollBottom()
		}
	default:
		return false
	}
	return true
}

func (a *attachUI) searchKey(k tui.Key) bool {
	if !a.screen.Searching() {
		if k.Name != "ctrl+f" {
			return false
		}
		a.openSearch()
		a.drawAll()
		return true
	}
	switch k.Name {
	case "esc", "ctrl+c":
		a.screen.CloseSearch()
	default:
		a.screen.SearchKey(k)
	}
	a.drawAll()
	return true
}

func (a *attachUI) attachKey(k tui.Key) bool {
	if k.Name == "ctrl+v" && !k.Alt {
		if a.clipBusy {
			return true
		}
		a.clipBusy = true
		if a.clipResults == nil {
			a.clipResults = make(chan clipResult, 1)
		}
		ch := a.clipResults
		go func() {
			img, err := attach.ReadClipboard()
			ch <- clipResult{img, err}
		}()
		return true
	}
	if k.Paste != "" {
		paths := attach.ImagePaths(k.Paste)
		if len(paths) == 0 {
			return false
		}
		var failed []string
		for _, p := range paths {
			img, err := attach.Load(p)
			if err == nil {
				err = a.editor.AddAttachment(img)
			}
			if err != nil {
				failed = append(failed, err.Error())
			}
		}
		a.attachHint = ""
		if len(failed) > 0 {
			a.attachHint = pasteFailureHint(failed)
		}
		return true
	}
	return false
}

func (a *attachUI) questionKey(k tui.Key) {
	if k.Name == "ctrl+c" {
		if a.opID != "" {
			op := a.opID
			a.doRPC(func(ctx context.Context) (func(), error) { return nil, a.client.Abort(ctx, op) })
		}
		return
	}
	r, done, err := a.choice.Handle(k)
	if !done {
		a.drawAll()
		return
	}
	qID := a.question.QuestionID
	a.closeQuestion()
	questions, ok := capability[questionControls](a, "Answering questions")
	if !ok {
		a.drawAll()
		return
	}
	a.doRPC(func(ctx context.Context) (func(), error) {
		if errors.Is(err, core.ErrDismissed) {
			return nil, questions.Dismiss(ctx, qID)
		}
		if errors.Is(err, core.ErrBack) {
			return nil, questions.Back(ctx, qID, r)
		}
		return nil, questions.Answer(ctx, qID, r)
	})
	a.drawAll()
}

const remoteQueueImageNotice = "Images can't be sent while steering or queuing a follow-up in a remote session. Send them after the reply finishes, or remove them."

const callosumSteerImageNotice = "Callosum corrections take text only. Press Alt+Enter to send this with its images after the run, or remove them."

func (a *attachUI) submit(text string, mode submitMode) {
	images := a.editor.TakeAttachments()
	trimmed := strings.TrimSpace(text)
	if trimmed != "/quit" {
		a.quitArmed = false
		a.unsentArmed = a.unsentArmed && trimmed == "/detach"
	}
	if strings.HasPrefix(trimmed, "/") && a.command(trimmed) {
		return
	}
	queued := mode != modeSend && a.opID != ""
	q := core.QueuedMessage{Text: text, Display: text, DisplayImages: images, FollowUp: mode == modeFollowUp}
	if a.target.callosum && mode != modeSend && a.holdCallosumInput(q) {
		return
	}
	if queued && !a.localHost && len(images) > 0 {
		a.restoreQueueDraft([]core.QueuedMessage{q})
		notice := remoteQueueImageNotice
		if a.target.callosum {
			notice = callosumSteerImageNotice
		}
		a.notice(tui.StyleDim, notice)
		return
	}
	if queued {
		a.submitHostedQueue(q)
		return
	}
	a.sendPrompt(q)
}

func (a *attachUI) sendPrompt(q core.QueuedMessage) {
	a.task, _, _ = strings.Cut(strings.TrimSpace(q.Text), "\n")
	a.commitUser(q)
	if a.target.callosum {
		a.promptCallosum(q)
		return
	}
	a.doRPC(func(ctx context.Context) (func(), error) {
		return nil, a.client.Prompt(ctx, q.Text, q.DisplayImages)
	})
}

func (a *attachUI) openModelPicker() {
	if (a.localHost || a.target.callosum) && !a.modelCatalogAvailable() {
		return
	}
	if len(a.models) == 0 {
		msg := "Model list not loaded yet."
		if a.modelCatalogReady {
			msg = "No models available."
		}
		a.notice(tui.StyleDim, msg)
		return
	}
	items := modelItems(a.models, a.state.Model, a.modelWindow)
	a.picker = tui.NewPicker("Model", items)
	a.picker.SetPlaceholder("Filter models…")
	a.picker.SelectValue(a.state.Model)
	a.pick = func(it tui.Item) { a.changeModel([]string{it.Value}, true) }
}

func (a *attachUI) openEffortPicker() {
	if len(a.state.Levels) == 0 {
		a.notice(tui.StyleDim, "This model does not support thinking levels.")
		return
	}
	a.picker = tui.NewPicker("Thinking level", levelItems(a.state.Levels, a.state.Thinking))
	a.picker.SetPlaceholder("Filter levels…")
	a.picker.SelectValue(a.state.Thinking)
	a.pick = func(it tui.Item) { a.changeEffort(it.Value, true) }
}

func (a *attachUI) cycleModel() {
	if !offers[modelControls](a.client) {
		a.unsupported("Switching models")
		return
	}
	models := a.models
	if a.localHost {
		if !a.modelCatalogAvailable() {
			return
		}
		models = a.scopedModels
		if len(models) < 2 {
			a.notice(tui.StyleDim, "Select at least two models with /scoped to switch with Ctrl+P.")
			return
		}
	}
	if len(models) < 2 {
		return
	}
	next := (slices.Index(models, a.state.Model) + 1) % len(models)
	if !a.localHost {
		a.changeModel(models[next:next+1], false)
		return
	}
	var candidates []string
	for _, ref := range slices.Concat(models[next:], models[:next]) {
		if ref != a.state.Model {
			candidates = append(candidates, ref)
		}
	}
	a.changeModel(candidates, false)
}

func (a *attachUI) cycleThinking() {
	lvls := a.state.Levels
	if len(lvls) < 2 {
		return
	}
	i := slices.Index(lvls, a.state.Thinking)
	a.changeEffort(lvls[(i+1)%len(lvls)], false)
}

func (a *attachUI) startTick() {
	a.stopTick()
	a.ticker = time.NewTicker(tickInterval)
	a.tick = a.ticker.C
}

func (a *attachUI) stopTick() {
	if a.ticker != nil {
		a.ticker.Stop()
		a.ticker, a.tick = nil, nil
	}
}

func (a *attachUI) paint(backlog bool) {
	if a.paintRestart(time.Now()) {
		return
	}
	if backlog && time.Since(a.painted) < paintInterval {
		return
	}
	if a.eventsDirty {
		a.eventsDirty = false
		a.drawLive()
		a.drawIndicator()
		a.drawStatus()
	}
	a.painted = time.Now()
	a.screen.Paint()
}

func (a *attachUI) drawAll() {
	a.eventsDirty = false
	if a.screen.Start() {
		a.screen.SetStart(a.startHeader())
	}
	a.drawLive()
	a.drawIndicator()
	a.drawPrompt()
	a.drawStatus()
}

func (a *attachUI) drawLive() {
	pending, _ := bulletRows(a.md.Pending(), a.replyBullet)
	tail := append(pending, a.liveTools()...)
	a.screen.SetLive(tail)
	a.screen.SetQueue(a.waitingRows(a.boxWidth() - 4))
}

func (a *attachUI) drawPrompt() {
	w := a.boxWidth()
	var lines []string
	var row, col int
	switch {
	case a.picker != nil:
		lines, row, col = tui.FilterBox(a.picker.Filter(), a.picker.Placeholder(), w, 1)
	case a.choice != nil:
		lines, row, col = a.choice.PromptBox(w, 1)
	default:
		lines, row, col = a.editor.RenderBox(w, 1)
	}
	a.screen.SetPrompt(lines, row, col)
	var panel tui.Panel
	switch {
	case a.choice != nil:
		panel = a.choice
	case a.picker != nil:
		panel = a.picker
	case a.help != nil:
		panel = a.help
	case a.result != nil:
		panel = a.result
	case a.mcpPanel != nil:
		panel = a.mcpPanel
	case a.tasks != nil:
		panel = a.tasks
	case a.agentPanel != nil:
		panel = a.agentPanel
	case a.menu != nil:
		panel = a.menu
	default:
		panel = a.hostedBtwPanel()
	}
	a.screen.SetMenu(panel)
	a.drawHostedAgents()

	left := modelText(a.state.Model, a.dupIDs)
	if a.state.Thinking != "" {
		left += tui.StyleDim + " · " + tui.StyleDimOff + tui.StyleAccent + cleanLine(a.state.Thinking) + tui.StyleFgOff
	}
	dim := func(s string) string { return tui.StyleDim + s + tui.StyleDimOff }
	var right string
	switch {
	case a.picker != nil:
		right = dim("enter select · esc close")
	case a.choice != nil:
		right = dim("enter select")
	case a.mcpPanel != nil && a.result == nil:
		right = dim(a.mcpKeys())
	case a.tasks != nil && a.result == nil:
		right = dim(a.hostedTasksKeys())
	case a.agentPanel != nil:
		right = dim(a.hostedAgentsHint())
	case a.menu != nil:
		it, _ := a.menu.Selected()
		right = dim(menuHint(enterRuns(a.menuTok.First, it)))
	case a.btw != nil:
		right = dim(a.hostedBtwHint(w, left))
	case a.ctrlC && !a.running:
		right = dim("Press Ctrl+C again to exit.")
	case a.attachHint != "":
		right = dim(a.attachHint)
	default:
		right = a.idleHint(left)
	}
	a.screen.SetHint(left, right)
}

// remoteHint formats the attach badge, stepping down when width is narrow.
func (a *attachUI) remoteHint(width int) string { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	if width <= 0 {
		return ""
	}
	if a.localHost {
		var peers []string
		for _, c := range a.clients {
			if c.ID == a.clientID {
				continue
			}
			name := c.Label
			if name == "" {
				name = c.Kind
			}
			if name == "" {
				name = "client"
			}
			peers = append(peers, name)
		}
		if len(peers) == 0 {
			return ""
		}
		text := tui.StyleWarn + "Synced: " + strings.Join(peers, ", ") + tui.StyleFgOff
		if tui.TextWidth(text) <= width {
			return text
		}
		return tui.Truncate(text, width)
	}
	if a.target.callosum {
		const name = "Callosum"
		if a.running {
			if h := runHint(width-tui.TextWidth(name+" · "), len(a.localNext)+len(a.queueDraft) > 0); h != "" {
				return name + tui.StyleDim + " · " + h + tui.StyleDimOff
			}
		}
		return tui.Truncate(name, width)
	}
	target := "Remote"
	if name := cleanLine(a.label); name != "" {
		target += " (" + name + ")"
	}
	colored := tui.StyleWarn + target + tui.StyleFgOff
	short := tui.StyleWarn + "Remote" + tui.StyleFgOff
	for _, hint := range []string{tui.StyleDim + "Run on: " + tui.StyleDimOff + colored, colored, short} {
		if tui.TextWidth(hint) <= width {
			return hint
		}
	}
	return tui.Truncate(short, width)
}

func (a *attachUI) drawStatus() {
	a.term.ReportStatus(a.programStatus())
	_, w := tui.StatusSpan(a.width, a.screen.Start())
	a.screen.SetStatus(a.statusLine(w))
}

func (a *attachUI) refreshGit() {
	if !a.localCheckout() || a.state.Cwd == "" || !slices.Contains(a.segments, "git") {
		return
	}
	a.git = gitBranch(a.state.Cwd)
	a.refresh(a.state.Cwd, a.segments)
}

func (a *attachUI) statusLine(width int) string {
	s := a.state
	cwd := s.Cwd
	if a.localCheckout() {
		cwd = tildePath(cwd)
	}
	window, hasContext, mcp := s.ContextWindow, s.ContextWindow > 0 || s.ContextTokens > 0, mcpSegmentText(s.MCPConnected, s.MCPEnabled)
	if a.target.callosum {
		window, hasContext, mcp = a.modelWindow(s.Model), s.ContextTokens > 0, ""
		if s.MCPEnabled > 0 {
			mcp = fmt.Sprintf("mcp %d", s.MCPEnabled)
		}
	}
	f := footer{callosum: a.target.callosum, cwd: cwd, sessionCwd: s.SessionCwd, model: s.Model, thinking: s.Thinking, git: &a.gitStatus, nerd: a.nerd,
		used: s.ContextTokens, window: window, hasContext: hasContext,
		mcp: mcp, jobs: s.RunningJobs, subagents: a.hostedAgentCount(), usage: s.Usage, failing: s.ChecksFailing, readOnly: s.ReadOnly,
		retry: a.retry, running: a.running, start: a.runStart}
	return f.line(a.segments, width)
}

func (a *attachUI) commit(lines ...string) {
	if len(lines) == 0 {
		return
	}
	a.screen.Commit(lines...)
	a.lastBlank = strings.TrimSpace(lines[len(lines)-1]) == ""
}

func (a *attachUI) gap() {
	a.flushToolGroup()
	if !a.lastBlank {
		a.commit("")
	}
}

func (a *attachUI) notice(style, text string) {
	a.gap()
	var lines []string
	for _, row := range tui.MarkContinuations(tui.WrapNotice(cleanLine(text), tui.NoticeWidth(a.width))) {
		lines = append(lines, style+row+tui.StyleReset)
	}
	a.commit(lines...)
}

func (a *attachUI) commitUser(in core.QueuedMessage) {
	a.screen.EndStart()
	a.screen.ScrollBottom()
	a.gap()
	a.markUser()
	a.screen.CommitUser(tui.UserBlockRefs(in.Display, attach.Chips(in.DisplayImages), a.inner(), "", nil)...)
	a.commit("")
}

func (a *attachUI) reply(rows []string) []string {
	out, bulleted := bulletRows(rows, a.replyBullet)
	a.replyBullet = bulleted
	return out
}

func (a *attachUI) writeThinking(text string) {
	a.thinkingLine += text
	for {
		i := strings.IndexByte(a.thinkingLine, '\n')
		if i < 0 {
			return
		}
		line := a.thinkingLine[:i]
		a.thinkingLine = a.thinkingLine[i+1:]
		a.addThinkingLine(line)
	}
}

func (a *attachUI) addThinkingLine(line string) {
	if strings.TrimSpace(line) == "" && !a.thinkBullet {
		return
	}
	a.toolGroup.addThinking(thinkingRowsAt(line, a.thinkBullet, a.inner()), a.thinkBullet)
	a.thinkBullet = true
	if a.toolGroup.thinkRows >= maxGroupThinkingRows {
		a.flushToolGroup()
	}
}

func (a *attachUI) endThinking() {
	if strings.TrimSpace(a.thinkingLine) != "" {
		a.addThinkingLine(a.thinkingLine)
	}
	a.thinkingLine, a.thinkBullet = "", false
}

func (a *attachUI) endStream() {
	a.endThinking()
	if a.mdStarted {
		a.mdStarted, a.mdHasText = false, false
		a.images.SetDir(a.state.Cwd)
		a.commit(a.reply(a.md.Flush())...)
		a.replyBullet = false
	}
}
