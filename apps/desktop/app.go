package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/review"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

type projectThread struct {
	runtime.ThreadItem
	Project string
	Host    string // the address of the paired host it lives on, "" for this Mac
}

type modelChoice struct {
	Upstream string `json:"upstream"`
	Model    string `json:"model"`
	Effort   string `json:"effort"`
}

// chat is one conversation. A new one has no id until its host accepts the
// first message.
type chat struct {
	queue           messageQueue
	side            *sideChat
	asking          sideAsk
	id              *ui.Signal[string]
	workspace       string                      // a folder of this Mac
	served          string                      // the folder of its paired host, a path only there
	machine         *ui.Signal[string]          // where its tools act, once saved
	override        *ui.Signal[*destination]    // chosen for this new chat alone
	assistant       string                      // set for an assistant's main chat
	host            string                      // the address of the paired host it lives on, "" for this Mac
	key             string                      // names an assistant among those of all hosts
	workOf, workRun string                      // set for a hosted assistant's project work, which is only read
	place           *placement                  // set for a chat opened from a project overview
	page            *overviewPage               // set for a project overview, which is no chat
	records         *recordPage                 // set for Today and the feedback journal, which are no chats
	automations     *automationsPage            // set for the automations, which are no chat
	event           *ui.Signal[automationEvent] // the one that started this chat, if any
	following       bool
	checkingWork    bool
	asked           string // the ID of the question opened from Today, shown first
	goal            string // the run to scroll to once its turn is loaded
	choice          *ui.Signal[modelChoice]
	unread          *ui.Signal[int]
	counted         bool // its replies were counted before, so that later ones are news
	look            *ui.Signal[runtime.AvatarItem]
	avatarProblem   *ui.Signal[string]
	applyingAvatar  *ui.Signal[bool]
	newFrom         *ui.Signal[int] // the turn of the first unread reply when the chat was opened, or 0
	title           *ui.Signal[string]
	turns           *ui.Signal[[]*turn]
	tabs            *ui.Signal[[]*tab]
	tab             *ui.Signal[*tab] // the one shown, or nil
	draft           *ui.Signal[string]
	problem         *ui.Signal[string]
	exchange        float32 // how tall the latest exchange last was in the menu bar panel
	unreadable      *ui.Signal[string]
	loading         *ui.Signal[bool]
	live            *ui.Signal[*turn]

	files             *ui.Signal[[]string]
	attachmentProblem *ui.Signal[string]

	// version changes as a run begins or ends, which makes earlier reads stale.
	version int
	// unconfirmed is a request whose acceptance is unknown. Sending the same
	// message again repeats it, so that the host runs it at most once.
	unconfirmed         *wire.StartRequest
	unconfirmedHost     string
	unconfirmedSteer    *wire.SteerRequest
	unconfirmedSteerRun string
	steering            bool
}

func newChat() *chat {
	return &chat{
		queue:         newMessageQueue(),
		machine:       ui.NewSignal(""),
		override:      ui.NewSignal[*destination](nil),
		event:         ui.NewSignal(automationEvent{}),
		look:          ui.NewSignalFunc(runtime.AvatarItem{}, func(x, y runtime.AvatarItem) bool { return reflect.DeepEqual(x, y) }),
		avatarProblem: ui.NewSignal(""), applyingAvatar: ui.NewSignal(false),
		tabs: ui.NewSignalFunc[[]*tab](nil, slices.Equal), tab: ui.NewSignal[*tab](nil),
		id: ui.NewSignal(""), title: ui.NewSignal(""), turns: ui.NewSignalFunc[[]*turn](nil, nil), draft: ui.NewSignal(""),
		files: ui.NewSignalFunc[[]string](nil, slices.Equal), attachmentProblem: ui.NewSignal(""), problem: ui.NewSignal(""), unreadable: ui.NewSignal(""), loading: ui.NewSignal(false), live: ui.NewSignal[*turn](nil), unread: ui.NewSignal(0), newFrom: ui.NewSignal(0),
	}
}

type app struct {
	ctx    context.Context //nolint:containedctx // The lifetime of the app, which outlives every handler.
	back   *backend
	cfg    *config
	ui     *ui.Context
	md     *markdown.Options
	chatMD *markdown.Options
	faces  map[string]*face // by assistant key

	chooseDefinition func(done func(string, error))
	chooseFolder     func(done func(string))
	chooseFiles      func(done func([]string))
	pasteDir         string
	dropCopy         func() // removes the file last copied from a reply
	enlarged         *ui.Signal[*enlargedImage]

	notice       *ui.Signal[string]
	sidebarOpen  *ui.Signal[bool]
	projectsOpen *ui.Signal[bool]
	recentsOpen  *ui.Signal[bool]
	searchOpen   *ui.Signal[bool]
	query        *ui.Signal[string]
	projectMenu  *ui.Signal[bool]
	modelMenu    *ui.Signal[bool]

	system                         system
	prefs                          preferences
	menu                           menuBar
	releaseAwake                   func()
	announced                      map[string]bool // by run ID
	watch                          threadWatch
	readingThreads                 bool
	notifyBlocked                  *ui.Signal[bool]
	clicked                        string             // the notification whose chat is still to be opened
	settings                       *ui.Signal[string] // the open settings page, or ""
	settingsQuery, settingsProblem *ui.Signal[string]
	editingAssistant               *ui.Signal[*assistantEditor]
	serversHost                    string // the runtime MCP servers opens on
	atLogin, usageLoading          *ui.Signal[bool]
	usage                          *ui.Signal[runtime.ProviderUsage]
	soma                           *ui.Signal[runtime.SomaStatus]
	somaServer                     *ui.Signal[string]
	somaLink                       *runtime.SomaConnector
	credentials                    credentials
	hosts                          *ui.Signal[[]*pairedHost]
	assistants                     *ui.Signal[[]assistant]
	helpers                        map[string]*chat // by assistant key
	expanded                       *ui.Signal[[]string]
	questions                      *ui.Signal[[]*question]
	threads                        *ui.Signal[[]projectThread]
	localThreads                   []projectThread
	site                           runtimeSite                        // where chats of this Mac can work
	destinations                   *ui.Signal[map[string]destination] // defaults by project, "" for all others
	destinationMenu                *ui.Signal[bool]
	projects                       *ui.Signal[[]string]
	pinned                         *ui.Signal[[]string]
	project                        *ui.Signal[string]
	current                        *ui.Signal[*chat]
	blank                          *chat
	chats                          map[string]*chat
	overviews                      map[string]*chat // by project
	today, feedback, automations   *chat
	visit                          int              // changes with each navigation, which makes earlier openings stale
	drafts                         map[string]*chat // new sessions by checkout
	history                        []*chat
	position                       *ui.Signal[int]
	choice                         *ui.Signal[modelChoice]
	catalog                        *ui.Signal[runtime.ModelCatalog]
	catalogSource                  link
	catalogRequest                 uint64
	loadingModels                  *ui.Signal[bool]
	now                            *ui.Signal[time.Time]

	filesIndex    fileIndex
	tabsOpen      *ui.Signal[bool]
	shell         []string // the program of terminals, or nil for the login shell
	terminals     []*terminal.Terminal
	summaryOpen   *ui.Signal[bool]
	reviewLoading *ui.Signal[bool]
	report        *ui.Signal[review.Report]
	reviewProblem *ui.Signal[string]

	composer       ui.Element
	showSkills     func()
	list           *ui.ListElement[*turn, int]
	turnID         int
	refreshN       int
	questionsN     int // changes as an answer makes earlier reads stale
	questionsPoll  poll
	assistantsPoll assistantRead
	reviewN        int
	ticking        bool
}

func newApp(ctx context.Context, back *backend, cfg *config) *app {
	blank := newChat()
	a := &app{
		ctx: ctx, back: back, cfg: cfg, md: markdownOptions(), chatMD: messengerMarkdown(), faces: map[string]*face{}, chats: map[string]*chat{}, overviews: map[string]*chat{}, drafts: map[string]*chat{}, blank: blank, history: []*chat{blank},
		prefs: newPreferences(cfg), menu: newMenuBar(cfg), announced: map[string]bool{}, notifyBlocked: ui.NewSignal(false), settings: ui.NewSignal(""), settingsQuery: ui.NewSignal(""), settingsProblem: ui.NewSignal(""),
		atLogin: ui.NewSignal(false), usageLoading: ui.NewSignal(false), usage: ui.NewSignalFunc[runtime.ProviderUsage](runtime.ProviderUsage{}, nil),
		soma: ui.NewSignalFunc[runtime.SomaStatus](runtime.SomaStatus{}, nil), somaServer: ui.NewSignal(""),
		enlarged: ui.NewSignal[*enlargedImage](nil),
		notice:   ui.NewSignal(""), sidebarOpen: ui.NewSignal(true), projectsOpen: ui.NewSignal(true), recentsOpen: ui.NewSignal(true), searchOpen: ui.NewSignal(false),
		query: ui.NewSignal(""), projectMenu: ui.NewSignal(false), modelMenu: ui.NewSignal(false),
		editingAssistant: ui.NewSignal[*assistantEditor](nil),
		assistants:       newAssistants(), questions: ui.NewSignalFunc[[]*question](nil, slices.Equal), helpers: map[string]*chat{}, expanded: ui.NewSignalFunc(slices.Clone(cfg.Expanded), slices.Equal),
		threads: ui.NewSignalFunc[[]projectThread](nil, slices.Equal),
		site:    newSite(), destinations: ui.NewSignalFunc(cfg.Destinations, maps.Equal), destinationMenu: ui.NewSignal(false),
		projects: ui.NewSignalFunc(slices.Clone(cfg.Projects), slices.Equal),
		pinned:   ui.NewSignalFunc(slices.Clone(cfg.Pinned), slices.Equal),
		project:  ui.NewSignal(cfg.Project), current: ui.NewSignal(blank), position: ui.NewSignal(0),
		choice:        ui.NewSignal(modelChoice{Upstream: cfg.Upstream, Model: cfg.Model, Effort: cfg.Effort}),
		loadingModels: ui.NewSignal(false), catalog: ui.NewSignalFunc[runtime.ModelCatalog](runtime.ModelCatalog{}, nil), now: ui.NewSignal(time.Now()),
		summaryOpen: ui.NewSignal(!cfg.HideSummary), tabsOpen: ui.NewSignal(false), reviewLoading: ui.NewSignal(false),
		report: ui.NewSignalFunc[review.Report](review.Report{}, nil), reviewProblem: ui.NewSignal(""),
	}
	a.today, a.feedback = newRecordChat(todayPage(back)), newRecordChat(feedbackPage(back))
	a.automations = newAutomationsChat()
	hosts := make([]*pairedHost, len(cfg.Hosts))
	for i, h := range cfg.Hosts {
		hosts[i] = newHost(h)
	}
	a.hosts = ui.NewSignalFunc(hosts, slices.Equal)
	if !slices.Contains(cfg.Projects, cfg.Project) && !a.isLoose(cfg.Project) {
		a.project.Set("")
	}
	return a
}

func (a *app) save() {
	if err := a.cfg.save(); err != nil {
		a.notice.Set("Could not save your settings: " + err.Error())
	}
}

func (a *app) refresh() {
	if a.ui == nil {
		return
	}
	if p := a.current.Peek().page; p != nil {
		a.loadOverview(p, false)
	}
	a.refreshRecords()
	a.refreshAutomations()
	a.refreshQueue(a.current.Peek())
	a.refreshSites()
	a.refreshThreads(true)
}

func (a *app) addProject() {
	if a.chooseFolder == nil {
		return
	}
	a.chooseFolder(func(dir string) {
		a.cfg.addProject(dir)
		a.projects.Set(slices.Clone(a.cfg.Projects))
		a.selectProject(dir)
		a.refresh()
	})
}

func (a *app) selectProject(dir string) {
	a.project.Set(dir)
	a.cfg.Project = dir
	a.save()
	a.blank.override.Set(nil)
	a.newChat()
}

func (a *app) togglePin(key string) {
	a.cfg.Pinned = toggled(a.cfg.Pinned, key)
	a.pinned.Set(slices.Clone(a.cfg.Pinned))
	a.save()
}

func (a *app) toggleProject(dir string) {
	a.cfg.Expanded = toggled(a.cfg.Expanded, dir)
	a.expanded.Set(slices.Clone(a.cfg.Expanded))
	a.save()
}

func (a *app) choiceOf(c *chat) *ui.Signal[modelChoice] {
	if c.choice != nil {
		return c.choice
	}
	if host := a.destinationOf(c).Host; host != "" {
		if h := a.host(host); h != nil {
			return h.choice
		}
		return ui.NewSignal(modelChoice{})
	}
	return a.choice
}

func (a *app) choose(c *chat, choice modelChoice) {
	if c.assistant != "" {
		if err := a.chooseAssistantModel(c, choice); err != nil {
			a.notice.Set("Could not save this model. " + err.Error())
		}
		return
	}
	if host := a.destinationNow(c).Host; host != "" {
		if h := a.host(host); h != nil {
			h.choice.Set(choice)
			a.saveHosts()
		}
		return
	}
	a.choice.Set(choice)
	a.cfg.Upstream, a.cfg.Model, a.cfg.Effort = choice.Upstream, choice.Model, choice.Effort
	a.save()
}

func (a *app) loadModels(refresh bool) {
	l := a.link(a.current.Peek())
	source := link{host: l.host, remote: l.remote}
	if l.host == "" {
		source.workspace = cmp.Or(l.workspace, a.back.home)
	}
	if source == a.catalogSource {
		if a.loadingModels.Peek() || !refresh && a.catalog.Peek().Version != 0 {
			return
		}
	} else {
		a.catalogSource = source
		a.catalog.Set(runtime.ModelCatalog{})
	}
	a.catalogRequest++
	request := a.catalogRequest
	a.loadingModels.Set(true)
	go func() {
		catalog := a.catalogOf(source, source.workspace)
		a.ui.Post(func() {
			if request != a.catalogRequest {
				return
			}
			a.loadingModels.Set(false)
			if catalog.Error != "" {
				catalog.Models = a.catalog.Peek().Models
				catalog.Upstreams = a.catalog.Peek().Upstreams
			}
			a.catalog.Set(catalog)
		})
	}()
}

func (a *app) newChat() {
	a.show(a.blank)
	if a.composer.Valid() {
		a.composer.Focus()
	}
}

func (a *app) show(c *chat) {
	if a.current.Peek() != c {
		a.history = append(a.history[:a.position.Peek()+1], c)
		a.position.Set(len(a.history) - 1)
	}
	a.display(c)
}

func (a *app) display(c *chat) {
	a.clicked = ""
	a.leaveRecords()
	a.reopenQuestions(c)
	a.current.Set(c)
	a.checkWork(c)
	a.refreshQueue(c)
	if c.page != nil {
		a.loadOverview(c.page, false)
	}
	a.refreshRecords()
	a.refreshAutomations()
	if a.tabsOpen.Peek() && len(c.tabs.Peek()) == 0 {
		a.addTab(c, &tab{})
	}
	if a.changesShown() || a.summaryOpen.Peek() && c.id.Peek() != "" && c.assistant == "" && c.host == "" {
		a.loadReview()
	}
}

func (a *app) move(by int) {
	to := a.position.Peek() + by
	if to < 0 || to >= len(a.history) {
		return
	}
	a.position.Set(to)
	a.display(a.history[to])
}

func (a *app) open(t projectThread) { a.openIn(t, nil) }

func (a *app) openIn(t projectThread, place *placement) {
	c := a.chats[t.key()]
	if c == nil {
		c = chatOf(t)
		a.chats[t.key()] = c
	}
	if place != nil {
		c.place = place
	}
	a.show(c)
	if c.live.Peek() == nil {
		a.load(c)
	}
}

func chatOf(t projectThread) *chat {
	c := newChat()
	if c.host = t.Host; t.Host != "" {
		c.served = t.Workspace
	} else {
		c.workspace = t.Workspace
	}
	c.id.Set(t.ID)
	c.title.Set(t.Title)
	return c
}

func (a *app) load(c *chat) {
	c.loading.Set(true)
	version := c.version
	l := a.link(c)
	go func() {
		event, eventErr := a.back.eventOf(a.ctx, l) // before the turns, which may end meanwhile
		view, err := a.read(l)
		commands := a.backgroundCommands(l, view)
		a.ui.Post(func() {
			c.loading.Set(false)
			if eventErr == nil {
				a.takeEvent(c, event)
			}
			if err != nil {
				if len(c.turns.Peek()) == 0 {
					c.unreadable.Set("Could not read this chat: " + err.Error())
				}
				return
			}
			c.unreadable.Set("")
			a.takeMachine(c, view.Machine)
			if version == c.version {
				a.showSaved(c, view, commands)
			}
		})
		last := len(view.Turns) - 1
		if err != nil || last < 0 || view.Turns[last].Outcome != outcomeUnfinished || l.workRun != "" {
			return
		}
		host, hostErr := a.reach(l)
		if hostErr != nil {
			return
		}
		if snap, live := liveSnapshot(a.ctx, host, view.Turns[last].RunID); live {
			a.ui.Post(func() { a.resume(c, snap, host) })
			return
		}
		host.CloseIdleConnections()
	}()
}

func (a *app) showSaved(c *chat, view runtime.ConversationView, commands []wire.CommandPreview) {
	if c.assistant != "" {
		c.id.Set(view.ID)
	}
	a.replaceTurns(c, view.Turns)
	if turns := c.turns.Peek(); len(turns) > 0 {
		turns[len(turns)-1].commands.Set(commands)
		if c.assistant != "" {
			a.awaitProjectLinks(c, turns[len(turns)-1], view.Turns[len(view.Turns)-1])
		}
	}
	a.checkWork(c)
	a.followEvent(c)
	a.revealGoal(c)
	a.noteReplies(c)
}

func (a *app) checkWork(c *chat) {
	if c.checkingWork || c.assistant != "" || c.live.Peek() != nil || a.current.Peek() != c {
		return
	}
	turns := c.turns.Peek()
	if len(turns) == 0 {
		return
	}
	last := turns[len(turns)-1]
	if last.outcome.Peek() != outcomeUnfinished {
		return
	}
	c.checkingWork = true
	a.ui.After(2*time.Second, func() {
		c.checkingWork = false
		turns := c.turns.Peek()
		if a.ctx.Err() != nil || a.current.Peek() != c || c.live.Peek() != nil || len(turns) == 0 {
			return
		}
		if !c.loading.Peek() && turns[len(turns)-1] == last {
			a.load(c)
		}
		a.checkWork(c)
	})
}

// takeMachine shows where a saved chat works, and no longer the changes of a
// folder it does not work in.
func (a *app) takeMachine(c *chat, machine string) {
	if !c.ordinary() || c.machine.Peek() == machine {
		return
	}
	c.machine.Set(machine)
	if a.current.Peek() == c && (a.changesShown() || a.summaryOpen.Peek()) {
		a.loadReview()
	}
}

func (a *app) replaceTurns(c *chat, items []runtime.TurnItem) {
	shown := c.turns.Peek()
	turns := make([]*turn, len(items))
	for i, item := range items {
		at := slices.IndexFunc(shown, func(t *turn) bool {
			return t.runID == item.RunID && t.outcome.Peek() == item.Outcome && t.text.Peek() == item.Answer
		})
		if at >= 0 {
			turns[i] = shown[at]
			if item.Outcome == outcomeUnfinished {
				turns[i].updateActivity(item)
			}
			turns[i].work.Set(item.ProjectWork)
			turns[i].sentFiles.Set(slices.Clone(item.Attachments))
			turns[i].outputs.Set(slices.Clone(item.Outputs))
			continue
		}
		a.turnID++
		turns[i] = savedTurn(a.turnID, item)
	}
	dateTurns(turns, time.Now())
	if !slices.Equal(turns, shown) {
		c.turns.Set(turns)
	}
}

// resume follows a run that was already going when the chat was opened.
func (a *app) resume(c *chat, snap wire.Snapshot, host *client.Client) {
	if c.live.Peek() != nil {
		return
	}
	turns := c.turns.Peek()
	i := slices.IndexFunc(turns, func(t *turn) bool { return t.runID == snap.RunID })
	if i < 0 || turns[i].outcome.Peek() != outcomeUnfinished {
		return
	}
	a.turnID++
	t := newTurn(a.turnID, turns[i].prompt)
	t.runID, t.files, t.started, t.sent = snap.RunID, turns[i].files, a.ui.Now(), turns[i].sent
	t.steering.Set(turns[i].steering.Peek())
	t.sentFiles.Set(turns[i].sentFiles.Peek())
	t.outputs.Set(turns[i].outputs.Peek())
	t.resumed = true
	if !t.sent.IsZero() {
		t.started = t.started.Add(-max(time.Since(t.sent), 0))
	}
	turns = slices.Clone(turns)
	turns[i] = t
	c.turns.Set(turns)
	a.begin(c, t)
	a.follow(c, t, host)
}

func (a *app) begin(c *chat, t *turn) {
	c.version++
	c.live.Set(t)
	dateTurns(c.turns.Peek(), time.Now())
	a.holdAwake()
	a.now.Set(a.ui.Now())
	if !a.ticking {
		a.ticking = true
		a.tick()
	}
}

func (a *app) tick() {
	a.ui.After(time.Second, func() {
		a.now.Set(a.ui.Now())
		if a.anyLive() {
			a.tick()
			return
		}
		a.ticking = false
		a.holdAwake()
	})
}

func (a *app) anyLive() bool {
	live := func(c *chat) bool { return c.live.Peek() != nil }
	if slices.ContainsFunc(a.history, live) || live(a.blank) {
		return true
	}
	for _, c := range a.helpers {
		if live(c) {
			return true
		}
	}
	return a.sideLive()
}

// workspace is the folder of the current chat, or "" if it works elsewhere.
func (a *app) workspace() string {
	c := a.current.Peek()
	if a.filesElsewhere(c) != "" {
		return ""
	}
	if c.workspace != "" {
		return c.workspace
	}
	return a.project.Peek()
}

func (a *app) sideCommand(c *chat, question string) {
	switch {
	case len(c.files.Peek()) > 0:
		c.problem.Set("Remove attachments before opening a side chat.")
	case c.asking.unconfirmed != nil && c.asking.unconfirmed.Prompt == question:
		a.openSide(c, question)
	case c.live.Peek() == nil:
		c.problem.Set("Start a reply first, or send your question without /side.")
	case !takesSides(c):
		c.problem.Set("Side chats are available in local project chats.")
	case c.live.Peek().runID == "":
		c.problem.Set("Wait for the runtime to accept this turn first.")
	default:
		c.problem.Set("")
		if question == "" {
			c.draft.Set("")
		}
		a.openSide(c, question)
	}
}

func (a *app) submit(c *chat) {
	if c.steering {
		return
	}
	if c.side != nil {
		a.submitSide(c)
		return
	}
	draft := c.draft.Peek()
	if name, question := cutSubmissionWord(strings.TrimSpace(draft)); name == "/side" {
		a.sideCommand(c, strings.TrimSpace(question))
		return
	}
	text, skill, command := parseSkillSubmission(draft)
	if command && (skill == "" || text == "") {
		c.problem.Set("Enter a skill name and a message: /skill:NAME PROMPT")
		return
	}
	if text == "" {
		return
	}
	if t := c.live.Peek(); t != nil {
		a.submitSteering(c, t, text, command)
		return
	}
	if len(c.queue.rows.Peek()) != 0 {
		c.problem.Set("Resolve the queued messages before starting a new turn.")
		a.refreshQueue(c)
		return
	}
	l := a.link(c)
	if command && (l.host != "" || l.assistant != "" || l.workRun != "") {
		c.problem.Set("Skill invocation is only available in local project chats.")
		return
	}
	if l.workRun != "" {
		return
	}
	if l.host == "" && l.workspace == "" {
		a.projectMenu.Set(true)
		return
	}
	files := slices.Clone(c.files.Peek())
	if problem := a.refusal(c, len(files)); problem != "" {
		c.problem.Set(problem)
		return
	}
	choice := a.choiceOf(c).Peek()
	if len(files) > attachment.MaxFiles {
		c.attachmentProblem.Set(attachmentLimit())
		return
	}
	req := wire.StartRequest{
		RequestID: rand.Text(), Prompt: text, ConversationID: l.conversation, Attachments: files,
		Upstream: choice.Upstream, Model: choice.Model, Effort: choice.Effort, Skill: skill, Machine: l.machine,
	}
	if last := c.unconfirmed; last != nil && c.unconfirmedHost == l.host && sameRequest(*last, req) {
		req = *last
	}
	a.turnID++
	t := newTurn(a.turnID, text)
	t.files, t.started, t.sent = baseNames(files), a.ui.Now(), time.Now()
	c.newFrom.Set(0)
	if c.title.Peek() == "" {
		c.title.Set(firstLine(text))
	}
	c.problem.Set("")
	c.draft.Set("")
	c.files.Set(nil)
	c.attachmentProblem.Set("")
	c.turns.Set(append(slices.Clone(c.turns.Peek()), t))
	a.begin(c, t)
	if a.current.Peek() == c && a.list != nil && a.list.Valid() {
		a.list.ScrollToEnd()
	}
	if a.menu.chat == c && a.menu.scroll.Valid() {
		a.menu.scroll.ScrollTo(0, math.MaxFloat32)
	}
	go a.start(c, t, l, req, draft)
}

func sameRequest(x, y wire.StartRequest) bool {
	return x.Prompt == y.Prompt && x.ConversationID == y.ConversationID && slices.Equal(x.Attachments, y.Attachments) &&
		x.Upstream == y.Upstream && x.Model == y.Model && x.Effort == y.Effort && x.Skill == y.Skill && x.Machine == y.Machine
}

func (a *app) start(c *chat, t *turn, l link, req wire.StartRequest, draft string) {
	restore := func(problem string) {
		if req.Skill != "" && c.draft.Peek() == "" {
			c.draft.Set(draft)
		}
		a.returnMessage(c, t, req, problem)
	}
	host, owner, err := a.ready(l)
	if err != nil {
		a.ui.Post(func() { restore("Nothing was sent. " + err.Error()) })
		return
	}
	req.Workspace = owner
	started, err := a.send(host, l, req)
	if err != nil {
		a.ui.Post(func() {
			if refused(err) {
				c.unconfirmed = nil
				restore("Not sent. " + err.Error())
				return
			}
			c.unconfirmed, c.unconfirmedHost = &req, l.host
			a.keepDestination(c, l)
			restore("The runtime did not confirm this message, so it may be running. Sending it again unchanged will not run it twice.")
		})
		return
	}
	a.ui.Post(func() {
		c.unconfirmed = nil
		t.runID = started.Run.RunID
		if c.assistant != "" {
			c.id.Set(started.Run.ConversationID)
		} else if c.id.Peek() == "" {
			if c.host = l.host; l.host != "" {
				c.served = owner
			} else {
				c.workspace = cmp.Or(started.Run.Workspace, owner)
			}
			c.machine.Set(req.Machine)
			a.chats[chatKey(l.host, started.Run.ConversationID)] = c
			c.id.Set(started.Run.ConversationID)
			if a.blank == c {
				a.blank = newChat()
			}
		}
		a.refresh()
		a.follow(c, t, host)
	})
}

// keepDestination makes a repeat of an unconfirmed message go where the first
// one went, even if a default changes meanwhile.
func (a *app) keepDestination(c *chat, l link) {
	if c.ordinary() && c.id.Peek() == "" {
		d := a.destinationNow(c)
		if d.Host != l.host || d.Machine != l.machine {
			d = destination{Host: l.host, Machine: l.machine}
		}
		c.override.Set(&d)
	}
}

func (a *app) returnMessage(c *chat, t *turn, req wire.StartRequest, problem string) {
	c.version++
	c.live.Set(nil)
	c.turns.Set(slices.DeleteFunc(slices.Clone(c.turns.Peek()), func(x *turn) bool { return x == t }))
	if c.id.Peek() == "" && c.assistant == "" {
		c.title.Set("")
	}
	if c.draft.Peek() == "" {
		c.draft.Set(req.Prompt)
	}
	if len(req.Attachments) > 0 {
		c.files.Set(mergeFiles(req.Attachments, c.files.Peek()))
	}
	c.problem.Set(problem)
}

// follow shows a run until its end. The host owns the run: leaving stops only
// the following.
func (a *app) follow(c *chat, t *turn, host *client.Client) {
	ctx, cancel := context.WithCancel(a.ctx)
	t.stopFollowing = cancel
	id := t.runID
	go func() {
		defer host.CloseIdleConnections()
		_, err := host.Follow(ctx, id, client.Latest(), func(f wire.Frame) error {
			a.ui.Post(func() { a.applyFrame(c, t, f) })
			return nil
		})
		if ctx.Err() != nil {
			return
		}
		a.ui.Post(func() {
			if c.live.Peek() != t {
				return
			}
			if err != nil {
				t.loseContact("Lost contact with the runtime. The work may still be going: " + err.Error())
			}
			a.endFollowing(c, t, err == nil, false)
			if err != nil {
				a.reconnect(c, id, reconnectDelay)
			}
		})
	}()
}

func (a *app) applyFrame(c *chat, t *turn, f wire.Frame) {
	if c.live.Peek() != t {
		return
	}
	t.apply(f)
	if f.Event != nil {
		t.heard.Set(a.ui.Now())
		if c.assistant != "" && f.Event.Kind == wire.EventProjectSession {
			a.checkAssistantHandoff(c, t)
		}
	}
}

func (a *app) endFollowing(c *chat, t *turn, finished, reload bool) {
	if t.stopFollowing != nil {
		t.stopFollowing()
	}
	c.version++
	c.live.Set(nil)
	if finished && t.mayHaveOutputs() {
		a.takeOutputs(c, t)
	}
	a.checkWork(c)
	a.announce(c, t)
	a.noteReplies(c)
	if reload || c.assistant != "" || finished && len(t.files) > 0 {
		a.load(c)
	}
	if c.assistant != "" && finished && t.done.Peek() {
		a.refreshChatAvatar(c)
	}
	a.refresh()
	if (a.changesShown() || a.summaryOpen.Peek() && c.assistant == "" && c.host == "") && a.current.Peek() == c {
		a.loadReview()
	}
}

const (
	reconnectDelay    = 2 * time.Second
	maxReconnectDelay = 30 * time.Second
)

func (a *app) reconnect(c *chat, run string, delay time.Duration) {
	a.ui.After(delay, func() {
		pending := slices.ContainsFunc(c.turns.Peek(), func(t *turn) bool {
			return t.runID == run && slices.Contains([]string{outcomeLost, outcomeUnfinished}, t.outcome.Peek())
		})
		if a.ctx.Err() != nil || c.live.Peek() != nil || !pending {
			return
		}
		if !c.loading.Peek() {
			a.load(c)
		}
		a.reconnect(c, run, min(2*delay, maxReconnectDelay))
	})
}

func (a *app) submitSteering(c *chat, t *turn, text string, skill bool) {
	switch {
	case skill:
		c.problem.Set("Wait for the current reply to finish before invoking a skill.")
	case len(c.files.Peek()) > 0:
		c.attachmentProblem.Set("Wait for the current reply to finish before sending attachments.")
	default:
		a.steer(c, t, text)
	}
}

func (a *app) steer(c *chat, t *turn, text string) {
	if t.runID == "" {
		return
	}
	req := wire.SteerRequest{RequestID: rand.Text(), Message: text}
	if last := c.unconfirmedSteer; last != nil && c.unconfirmedSteerRun == t.runID && last.Message == text {
		req = *last
	}
	c.steering = true
	c.problem.Set("")
	id, l, draft := t.runID, a.link(c), c.draft.Peek()
	go func() {
		var snap wire.Snapshot
		var snapErr error
		err := a.onHost(l, func(ctx context.Context, host *client.Client) error {
			_, steerErr := host.Steer(ctx, id, req)
			if client.IsCode(steerErr, wire.CodeNotSteerable) {
				readCtx, cancel := context.WithTimeout(a.ctx, readTimeout)
				defer cancel()
				snap, snapErr = host.Snapshot(readCtx, id)
			}
			return steerErr
		})
		a.ui.Post(func() {
			c.steering = false
			c.unconfirmedSteer, c.unconfirmedSteerRun = nil, ""
			if err == nil {
				t.steering.Set(append(slices.Clone(t.steering.Peek()), text))
				if c.draft.Peek() == draft {
					c.draft.Set("")
				}
				return
			}
			if client.IsCode(err, wire.CodeNotSteerable) {
				a.reconcileSteering(c, t, snap, snapErr)
				return
			}
			if !refused(err) {
				c.unconfirmedSteer, c.unconfirmedSteerRun = &req, id
			}
			if c.assistant != "" && client.IsCode(err, wire.CodeInternal) {
				c.problem.Set(c.title.Peek() + " can't take messages while working: its host runs an older version of Callosum. Send it again when the reply is done, or update the host.")
				return
			}
			c.problem.Set("Could not confirm your message: " + err.Error())
		})
	}()
}

func (a *app) reconcileSteering(c *chat, t *turn, snap wire.Snapshot, err error) {
	if c.live.Peek() == t {
		switch {
		case err == nil && snap.Status == wire.StatusEnded:
			t.apply(wire.Frame{Snapshot: &snap})
			a.endFollowing(c, t, true, true)
		case err == nil && snap.NotOwned, client.IsCode(err, wire.CodeUnknownRun):
			t.loseContact("This runtime can no longer show the reply.")
			a.endFollowing(c, t, false, true)
		}
	}
	if c.live.Peek() != nil {
		c.problem.Set("Your message wasn’t sent. Wait for the reply to finish, then send it again.")
	} else {
		c.problem.Set("Your message wasn’t sent. Send it again when you’re ready.")
	}
}

func (a *app) stop(c *chat) {
	t := c.live.Peek()
	if t == nil || t.runID == "" {
		return
	}
	id, l := t.runID, a.link(c)
	go func() {
		err := a.onHost(l, func(ctx context.Context, host *client.Client) error {
			if l.host != "" && l.assistant != "" {
				_, stopErr := host.StopAssistantChat(ctx, l.assistant)
				return stopErr
			}
			_, cancelErr := host.Cancel(ctx, id)
			return cancelErr
		})
		if err != nil {
			a.ui.Post(func() { c.problem.Set("Could not confirm the stop: " + err.Error()) })
		}
	}()
}

func (a *app) loadReview() {
	a.reviewN++
	n, workspace := a.reviewN, a.workspace()
	if place := a.filesElsewhere(a.current.Peek()); place != "" {
		a.reviewLoading.Set(false)
		a.report.Set(review.Report{})
		a.reviewProblem.Set("This chat works on " + place + ". Its files are not on this Mac.")
		return
	}
	if workspace == "" {
		a.report.Set(review.Report{})
		a.reviewProblem.Set("Choose a project to review its changes.")
		return
	}
	if a.isLoose(workspace) {
		a.reviewLoading.Set(false)
		a.report.Set(review.Report{})
		a.reviewProblem.Set("This chat has no project, so there are no changes to review.")
		return
	}
	a.reviewLoading.Set(true)
	go func() {
		report, err := a.back.review(a.ctx, workspace)
		a.ui.Post(func() {
			if n != a.reviewN {
				return
			}
			a.reviewLoading.Set(false)
			a.reviewProblem.Set("")
			if err != nil {
				a.reviewProblem.Set(err.Error())
			}
			a.report.Set(report)
		})
	}()
}

func (a *app) matching() []projectThread {
	q := strings.ToLower(strings.TrimSpace(a.query.Get()))
	pinned := a.pinned.Get()
	return slices.DeleteFunc(slices.Clone(a.threads.Get()), func(t projectThread) bool {
		if q == "" {
			return slices.Contains(pinned, t.key())
		}
		return !strings.Contains(strings.ToLower(t.Title+" "+a.threadPlace(t)+" "+t.OriginalTitle), q)
	})
}

// threadPlace names the project of a chat, or the paired host it lives on.
func (a *app) threadPlace(t projectThread) string {
	if t.Host != "" {
		return a.hostNamed(t.Host, "")
	}
	return a.projectName(t.Project)
}

func (a *app) pinnedThreads() []projectThread {
	if strings.TrimSpace(a.query.Get()) != "" {
		return nil
	}
	pinned := a.pinned.Get()
	return slices.DeleteFunc(slices.Clone(a.threads.Get()), func(t projectThread) bool { return !slices.Contains(pinned, t.key()) })
}
