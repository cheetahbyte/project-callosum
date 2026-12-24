package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/review"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

type projectThread struct {
	runtime.ThreadItem
	Project string
}

type modelChoice struct {
	Upstream string `json:"upstream"`
	Model    string `json:"model"`
	Effort   string `json:"effort"`
}

// chat is one conversation. A new one has no id until its host accepts the
// first message.
type chat struct {
	id         *ui.Signal[string]
	workspace  string
	assistant  string // set for an assistant's main chat
	choice     *ui.Signal[modelChoice]
	unread     *ui.Signal[int]
	look       runtime.AvatarItem
	newFrom    *ui.Signal[int] // the turn of the first unread reply when the chat was opened, or 0
	title      *ui.Signal[string]
	turns      *ui.Signal[[]*turn]
	draft      *ui.Signal[string]
	files      *ui.Signal[[]string]
	problem    *ui.Signal[string]
	unreadable *ui.Signal[string]
	loading    *ui.Signal[bool]
	live       *ui.Signal[*turn]
	// version changes as a run begins or ends, which makes earlier reads stale.
	version int
	// unconfirmed is a request whose acceptance is unknown. Sending the same
	// message again repeats it, so that the host runs it at most once.
	unconfirmed      *wire.StartRequest
	unconfirmedSteer *wire.SteerRequest
}

func newChat() *chat {
	return &chat{
		id: ui.NewSignal(""), title: ui.NewSignal(""), turns: ui.NewSignalFunc[[]*turn](nil, nil), draft: ui.NewSignal(""),
		files: ui.NewSignalFunc[[]string](nil, slices.Equal), problem: ui.NewSignal(""), unreadable: ui.NewSignal(""), loading: ui.NewSignal(false), live: ui.NewSignal[*turn](nil), unread: ui.NewSignal(0), newFrom: ui.NewSignal(0),
	}
}

type app struct {
	ctx    context.Context //nolint:containedctx // The lifetime of the app, which outlives every handler.
	back   *backend
	cfg    *config
	ui     *ui.Context
	md     *markdown.Options
	chatMD *markdown.Options
	faces  map[string]*face // by assistant ID

	chooseFolder func(done func(string))
	chooseFiles  func(done func([]string))

	notice       *ui.Signal[string]
	sidebarOpen  *ui.Signal[bool]
	projectsOpen *ui.Signal[bool]
	searchOpen   *ui.Signal[bool]
	query        *ui.Signal[string]
	projectMenu  *ui.Signal[bool]
	modelMenu    *ui.Signal[bool]

	assistants *ui.Signal[[]runtime.AssistantItem]
	helpers    map[string]*chat // by assistant ID
	expanded   *ui.Signal[[]string]
	questions  *ui.Signal[[]*question]
	threads    *ui.Signal[[]projectThread]
	projects   *ui.Signal[[]string]
	pinned     *ui.Signal[[]string]
	project    *ui.Signal[string]
	current    *ui.Signal[*chat]
	blank      *chat
	chats      map[string]*chat
	history    []*chat
	position   *ui.Signal[int]
	choice     *ui.Signal[modelChoice]
	catalog    *ui.Signal[runtime.ModelCatalog]
	now        *ui.Signal[time.Time]

	reviewOpen    *ui.Signal[bool]
	reviewLoading *ui.Signal[bool]
	report        *ui.Signal[review.Report]
	reviewProblem *ui.Signal[string]

	composer                      ui.Element
	list                          *ui.ListElement[*turn, int]
	turnID                        int
	refreshN                      int
	questionsN                    int // changes as an answer makes earlier reads stale
	questionsPoll, assistantsPoll poll
	reviewN                       int
	ticking                       bool
}

func newApp(ctx context.Context, back *backend, cfg *config) *app {
	blank := newChat()
	a := &app{
		ctx: ctx, back: back, cfg: cfg, md: markdownOptions(), chatMD: messengerMarkdown(), faces: map[string]*face{}, chats: map[string]*chat{}, blank: blank, history: []*chat{blank},
		notice: ui.NewSignal(""), sidebarOpen: ui.NewSignal(true), projectsOpen: ui.NewSignal(true), searchOpen: ui.NewSignal(false),
		query: ui.NewSignal(""), projectMenu: ui.NewSignal(false), modelMenu: ui.NewSignal(false),
		assistants: newAssistants(), questions: ui.NewSignalFunc[[]*question](nil, slices.Equal), helpers: map[string]*chat{}, expanded: ui.NewSignalFunc(slices.Clone(cfg.Expanded), slices.Equal),
		threads:  ui.NewSignalFunc[[]projectThread](nil, slices.Equal),
		projects: ui.NewSignalFunc(slices.Clone(cfg.Projects), slices.Equal),
		pinned:   ui.NewSignalFunc(slices.Clone(cfg.Pinned), slices.Equal),
		project:  ui.NewSignal(cfg.Project), current: ui.NewSignal(blank), position: ui.NewSignal(0),
		choice:  ui.NewSignal(modelChoice{Upstream: cfg.Upstream, Model: cfg.Model, Effort: cfg.Effort}),
		catalog: ui.NewSignalFunc[runtime.ModelCatalog](runtime.ModelCatalog{}, nil), now: ui.NewSignal(time.Now()),
		reviewOpen: ui.NewSignal(false), reviewLoading: ui.NewSignal(false),
		report: ui.NewSignalFunc[review.Report](review.Report{}, nil), reviewProblem: ui.NewSignal(""),
	}
	if !slices.Contains(cfg.Projects, cfg.Project) {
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
	a.refreshN++
	n, projects := a.refreshN, slices.Clone(a.projects.Peek())
	go func() {
		threads, err := a.back.threads(a.ctx, projects)
		a.ui.Post(func() {
			if n != a.refreshN {
				return
			}
			a.threads.Set(threads)
			if err != nil {
				a.notice.Set(err.Error())
			}
			for _, t := range threads {
				if c := a.chats[t.ID]; c != nil {
					c.title.Set(t.Title)
				}
			}
		})
	}()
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
	a.newChat()
}

func (a *app) togglePin(id string) {
	a.cfg.Pinned = toggled(a.cfg.Pinned, id)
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
	return a.choice
}

func (a *app) choose(c *chat, choice modelChoice) {
	if c.assistant != "" {
		c.choice.Set(choice)
		a.cfg.AssistantModels[c.assistant] = choice
		a.save()
		return
	}
	a.choice.Set(choice)
	a.cfg.Upstream, a.cfg.Model, a.cfg.Effort = choice.Upstream, choice.Model, choice.Effort
	a.save()
}

func (a *app) loadModels() {
	workspace := a.workspace()
	if workspace == "" {
		workspace = a.back.home
	}
	go func() {
		catalog := a.back.models(a.ctx, workspace)
		a.ui.Post(func() { a.catalog.Set(catalog) })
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
	a.reopenQuestions(c)
	a.current.Set(c)
	if a.reviewOpen.Peek() {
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

func (a *app) open(t projectThread) {
	c := a.chats[t.ID]
	if c == nil {
		c = newChat()
		c.id.Set(t.ID)
		c.workspace = t.Workspace
		c.title.Set(t.Title)
		a.chats[t.ID] = c
	}
	a.show(c)
	if c.live.Peek() == nil {
		a.load(c)
	}
}

func (a *app) load(c *chat) {
	c.loading.Set(true)
	version := c.version
	workspace, id := a.target(c)
	go func() {
		view, err := a.read(c.assistant, workspace, id)
		a.ui.Post(func() {
			c.loading.Set(false)
			if err != nil {
				if len(c.turns.Peek()) == 0 {
					c.unreadable.Set("Could not read this chat: " + err.Error())
				}
				return
			}
			c.unreadable.Set("")
			if version == c.version {
				if c.assistant != "" {
					c.id.Set(view.ID)
				}
				a.replaceTurns(c, view.Turns)
				a.noteReplies(c)
			}
		})
		last := len(view.Turns) - 1
		if err != nil || last < 0 || view.Turns[last].Outcome != outcomeUnfinished {
			return
		}
		host, _, hostErr := a.back.host(a.ctx, workspace, id)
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

func (a *app) replaceTurns(c *chat, items []runtime.TurnItem) {
	shown := c.turns.Peek()
	turns := make([]*turn, len(items))
	for i, item := range items {
		at := slices.IndexFunc(shown, func(t *turn) bool {
			return t.runID == item.RunID && t.outcome.Peek() == item.Outcome && t.text.Peek() == item.Answer
		})
		if at >= 0 {
			turns[i] = shown[at]
			turns[i].work.Set(item.ProjectWork)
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
	if i < 0 {
		return
	}
	a.turnID++
	t := newTurn(a.turnID, turns[i].prompt)
	t.runID, t.files, t.started, t.sent = snap.RunID, turns[i].files, a.ui.Now(), turns[i].sent
	t.steering.Set(turns[i].steering.Peek())
	turns = slices.Clone(turns)
	turns[i] = t
	c.turns.Set(turns)
	a.begin(c, t)
	go a.follow(c, t, snap.RunID, host)
}

func (a *app) begin(c *chat, t *turn) {
	c.version++
	c.live.Set(t)
	dateTurns(c.turns.Peek(), time.Now())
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
	return false
}

func (a *app) read(assistant, workspace, conversation string) (runtime.ConversationView, error) {
	if assistant != "" {
		return a.back.assistantConversation(a.ctx, assistant)
	}
	return a.back.conversation(a.ctx, workspace, conversation)
}

// target returns the workspace whose host runs the chat, and the conversation
// that may have been placed there from another one. Assistants' main chats
// belong to the host of the home directory.
func (a *app) target(c *chat) (workspace, conversation string) {
	if c.assistant != "" {
		return a.back.home, ""
	}
	return cmp.Or(c.workspace, a.project.Peek()), c.id.Peek()
}

func (a *app) workspace() string {
	if c := a.current.Peek(); c.workspace != "" {
		return c.workspace
	}
	return a.project.Peek()
}

func (a *app) submit() {
	c := a.current.Peek()
	text := strings.TrimSpace(c.draft.Peek())
	if text == "" {
		return
	}
	if t := c.live.Peek(); t != nil {
		a.steer(c, t, text)
		return
	}
	workspace, conversation := a.target(c)
	if workspace == "" {
		a.projectMenu.Set(true)
		return
	}
	choice, files := a.choiceOf(c).Peek(), slices.Clone(c.files.Peek())
	req := wire.StartRequest{
		RequestID: rand.Text(), Prompt: text, ConversationID: conversation, Attachments: files,
		Upstream: choice.Upstream, Model: choice.Model, Effort: choice.Effort,
	}
	if last := c.unconfirmed; last != nil && sameRequest(*last, req) {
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
	c.turns.Set(append(slices.Clone(c.turns.Peek()), t))
	a.begin(c, t)
	if a.list != nil && a.list.Valid() {
		a.list.ScrollToEnd()
	}
	go a.start(c, t, workspace, req)
}

func sameRequest(x, y wire.StartRequest) bool {
	return x.Prompt == y.Prompt && x.ConversationID == y.ConversationID && slices.Equal(x.Attachments, y.Attachments) &&
		x.Upstream == y.Upstream && x.Model == y.Model && x.Effort == y.Effort
}

func (a *app) start(c *chat, t *turn, workspace string, req wire.StartRequest) {
	host, owner, err := a.back.ready(a.ctx, workspace, req.ConversationID)
	if err != nil {
		a.ui.Post(func() { a.returnMessage(c, t, req, "Nothing was sent. "+err.Error()) })
		return
	}
	req.Workspace = owner
	ctx, cancel := context.WithTimeout(a.ctx, callTimeout)
	var started wire.StartResponse
	if c.assistant != "" {
		started, err = host.LocalChat(ctx, wire.LocalChatRequest{
			RequestID: req.RequestID, AssistantID: c.assistant, Prompt: req.Prompt, Attachments: req.Attachments,
			Upstream: req.Upstream, Model: req.Model, Effort: req.Effort, Workspace: owner, Questions: true,
		})
	} else {
		started, err = host.Start(ctx, req)
	}
	cancel()
	if err != nil {
		a.ui.Post(func() {
			if refused(err) {
				c.unconfirmed = nil
				a.returnMessage(c, t, req, "Not sent. "+err.Error())
				return
			}
			c.unconfirmed = &req
			a.returnMessage(c, t, req, "The runtime did not confirm this message, so it may be running. Sending it again unchanged will not run it twice.")
		})
		return
	}
	a.ui.Post(func() {
		c.unconfirmed = nil
		t.runID = started.Run.RunID
		if c.assistant != "" {
			c.id.Set(started.Run.ConversationID)
		} else if c.id.Peek() == "" {
			c.workspace = cmp.Or(started.Run.Workspace, owner)
			a.chats[started.Run.ConversationID] = c
			c.id.Set(started.Run.ConversationID)
			if a.blank == c {
				a.blank = newChat()
			}
		}
		a.refresh()
	})
	a.follow(c, t, started.Run.RunID, host)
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
	if len(c.files.Peek()) == 0 {
		c.files.Set(req.Attachments)
	}
	c.problem.Set(problem)
}

// follow shows a run until its end. The host owns the run: leaving stops only
// the following.
func (a *app) follow(c *chat, t *turn, id string, host *client.Client) {
	defer host.CloseIdleConnections()
	_, err := host.Follow(a.ctx, id, client.Latest(), func(f wire.Frame) error {
		a.ui.Post(func() { t.apply(f) })
		return nil
	})
	if a.ctx.Err() != nil {
		return
	}
	a.ui.Post(func() {
		if err != nil {
			t.failure.Set("Lost contact with the runtime. The work may still be going: " + err.Error())
			t.outcome.Set(outcomeLost)
			t.done.Set(true)
		}
		if c.live.Peek() == t {
			c.version++
			c.live.Set(nil)
		}
		a.noteReplies(c)
		if c.assistant != "" {
			a.load(c)
		}
		a.refresh()
		if a.reviewOpen.Peek() && a.current.Peek() == c {
			a.loadReview()
		}
	})
}

func (a *app) steer(c *chat, t *turn, text string) {
	if t.runID == "" {
		return
	}
	req := wire.SteerRequest{RequestID: rand.Text(), Message: text}
	if last := c.unconfirmedSteer; last != nil && last.Message == text {
		req = *last
	}
	c.draft.Set("")
	c.problem.Set("")
	id := t.runID
	workspace, conversation := a.target(c)
	go func() {
		err := a.onHost(workspace, conversation, func(ctx context.Context, host *client.Client) error {
			_, steerErr := host.Steer(ctx, id, req)
			return steerErr
		})
		a.ui.Post(func() {
			c.unconfirmedSteer = nil
			if err == nil {
				t.steering.Set(append(slices.Clone(t.steering.Peek()), text))
				return
			}
			if !refused(err) {
				c.unconfirmedSteer = &req
			}
			if c.draft.Peek() == "" {
				c.draft.Set(text)
			}
			c.problem.Set("Could not confirm your message: " + err.Error())
		})
	}()
}

func (a *app) stop() {
	c := a.current.Peek()
	t := c.live.Peek()
	if t == nil || t.runID == "" {
		return
	}
	id := t.runID
	workspace, conversation := a.target(c)
	go func() {
		err := a.onHost(workspace, conversation, func(ctx context.Context, host *client.Client) error {
			_, cancelErr := host.Cancel(ctx, id)
			return cancelErr
		})
		if err != nil {
			a.ui.Post(func() { c.problem.Set("Could not confirm the stop: " + err.Error()) })
		}
	}()
}

func (a *app) onHost(workspace, conversation string, call func(context.Context, *client.Client) error) error {
	host, _, err := a.back.host(a.ctx, workspace, conversation)
	if err != nil {
		return err
	}
	defer host.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(a.ctx, callTimeout)
	defer cancel()
	return call(ctx, host)
}

func (a *app) toggleReview() {
	open := !a.reviewOpen.Peek()
	a.reviewOpen.Set(open)
	if open {
		a.loadReview()
	}
}

func (a *app) loadReview() {
	a.reviewN++
	n, workspace := a.reviewN, a.workspace()
	if workspace == "" {
		a.report.Set(review.Report{})
		a.reviewProblem.Set("Choose a project to review its changes.")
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
			return slices.Contains(pinned, t.ID)
		}
		return !strings.Contains(strings.ToLower(t.Title+" "+filepath.Base(t.Project)), q)
	})
}

func (a *app) pinnedThreads() []projectThread {
	if strings.TrimSpace(a.query.Get()) != "" {
		return nil
	}
	pinned := a.pinned.Get()
	return slices.DeleteFunc(slices.Clone(a.threads.Get()), func(t projectThread) bool { return !slices.Contains(pinned, t.ID) })
}
