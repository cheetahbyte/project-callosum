package main

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	automationsName = "Automations"
	automationsIdle = 2 * time.Second
	automationsBusy = time.Second
	admissionGrace  = time.Minute // after it, a delivery without a run was interrupted
	eventsListed    = 50
	sourceCI        = "ci"
)

// automationsPage lists the event rules of all projects on this Mac and what
// their events started. Like Today, it stands among the chats of the window.
type automationsPage struct {
	rules   *ui.Signal[[]automationRule]
	events  *ui.Signal[[]automationEvent]
	targets *ui.Signal[[]ruleTarget]
	known   *ui.Signal[bool]
	loading *ui.Signal[bool]
	problem *ui.Signal[string]
	chosen  *ui.Signal[int64] // the event whose details are shown
	opening *ui.Signal[int64]
	missed  *ui.Signal[eventMiss]
	whole   *ui.Signal[bool]
	adding  *ui.Signal[bool]
	request int
}

type eventMiss struct {
	id     int64
	reason string
}

type automationRule struct {
	id, workspace, title string
	objective, detail    string
	ended                bool
}

// ruleTarget is an active responsibility that a new rule can start.
type ruleTarget struct{ id, workspace, name string }

// automationEvent is one delivery of an event to one rule, or to none.
type automationEvent struct {
	id              int64
	title, status   string
	source, place   string
	summary, link   string
	rule, when      string
	look            recordLook
	investigation   recordTarget
	hasConversation bool
}

type automationsRead struct {
	rules    []automationRule
	events   []automationEvent
	targets  []ruleTarget
	problems []string
}

type assigned struct {
	runtime.Responsibility
	assistant string
	work      map[string]runtime.AssistantWork // by trigger
}

func newAutomationsChat() *chat {
	c := newChat()
	c.title.Set(automationsName)
	c.automations = &automationsPage{
		rules: ui.NewSignalFunc[[]automationRule](nil, slices.Equal), events: ui.NewSignalFunc[[]automationEvent](nil, slices.Equal),
		targets: ui.NewSignalFunc[[]ruleTarget](nil, slices.Equal), known: ui.NewSignal(false), loading: ui.NewSignal(false), problem: ui.NewSignal(""),
		chosen: ui.NewSignal(int64(0)), opening: ui.NewSignal(int64(0)), missed: ui.NewSignal(eventMiss{}), whole: ui.NewSignal(false), adding: ui.NewSignal(false),
	}
	return c
}

func (b *backend) assigned(ctx context.Context) (map[string]assigned, error) {
	rt := b.runtime(b.home)
	people, err := rt.Assistants(ctx)
	if err != nil {
		return nil, err
	}
	all := map[string]assigned{}
	for _, x := range people {
		view, inspectErr := rt.InspectAssistant(ctx, x.ID)
		if inspectErr != nil {
			return nil, inspectErr
		}
		for _, r := range view.Responsibilities {
			work := map[string]runtime.AssistantWork{}
			for _, w := range r.Work {
				work[w.ID] = w
			}
			all[r.ID] = assigned{Responsibility: r.Responsibility, assistant: x.Name, work: work}
		}
	}
	return all, nil
}

// automations reads the projects of the sidebar and every other checkout with a
// responsibility. One that is gone can start nothing and is left out.
func (b *backend) automations(ctx context.Context, projects []string) (automationsRead, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	var out automationsRead
	duties, err := b.assigned(ctx)
	if err != nil {
		return out, err
	}
	dirs := make([]string, 0, len(projects)+len(duties))
	for _, dir := range projects {
		dirs = append(dirs, resolved(dir))
	}
	for _, r := range duties {
		dirs = append(dirs, r.Workspace)
	}
	slices.Sort(dirs)
	for _, dir := range slices.Compact(dirs) {
		if info, statErr := os.Stat(dir); statErr != nil || !info.IsDir() {
			continue
		}
		b.readAutomations(ctx, dir, duties, &out)
	}
	slices.SortFunc(out.targets, func(x, y ruleTarget) int { return cmp.Or(cmp.Compare(x.name, y.name), cmp.Compare(x.id, y.id)) })
	slices.SortFunc(out.events, func(x, y automationEvent) int { return cmp.Compare(y.id, x.id) })
	out.events = out.events[:min(len(out.events), eventsListed)]
	return out, nil
}

func (b *backend) readAutomations(ctx context.Context, dir string, duties map[string]assigned, out *automationsRead) {
	rt := b.runtime(dir)
	place := b.placeName(ctx, dir)
	for _, r := range duties {
		if r.Workspace == dir && !r.Ended() {
			out.targets = append(out.targets, ruleTarget{id: r.ID, workspace: dir, name: joinDetail(r.assistant, firstLine(r.Objective), place)})
		}
	}
	rules, err := rt.EventRules(ctx)
	var deliveries []runtime.EventDelivery
	if err == nil {
		deliveries, err = rt.EventDeliveries(ctx, eventsListed)
	}
	if err != nil {
		out.problems = append(out.problems, place+": "+err.Error())
		return
	}
	titles := map[string]string{}
	for _, r := range rules {
		duty, sources := duties[r.ResponsibilityID], make([]string, len(r.Sources))
		for i, source := range r.Sources {
			sources[i] = sourceName(source)
		}
		titles[r.ID] = ruleTitle(r.Kind, r.Subject)
		out.rules = append(out.rules, automationRule{
			id: r.ID, workspace: dir, title: titles[r.ID], objective: joinDetail(duty.assistant, firstLine(duty.Objective)),
			detail: joinDetail(place, strings.Join(sources, ", ")), ended: duty.Ended(),
		})
	}
	now := time.Now()
	for _, d := range deliveries {
		e := eventRecord(d, duties[d.ResponsibilityID], place, now)
		e.investigation.workspace = dir
		e.rule = titles[d.RuleID]
		if d.RuleID != "" && e.rule == "" {
			e.rule = "Removed since"
		}
		out.events = append(out.events, e)
	}
}

// placeName avoids the random folder names of workspaces made by the runtime.
func (b *backend) placeName(ctx context.Context, dir string) string {
	switch {
	case dir == resolved(b.home):
		return "Home folder"
	case dir == b.looseDir():
		return "No project"
	case filepath.Dir(dir) != resolved(filepath.Join(b.dataDir, "workspaces")):
		return filepath.Base(dir)
	}
	places := map[string]string{}
	b.nameProject(ctx, dir, places, map[string]string{})
	return cmp.Or(places[dir], "Workspace")
}

func eventRecord(d runtime.EventDelivery, duty assigned, place string, now time.Time) automationEvent {
	e := automationEvent{
		id: d.ID, title: eventTitle(d.Kind, d.Subject), source: sourceName(d.Source), place: place, summary: d.Summary, link: d.Link,
		when: overviewTime(d.DeliveredAt, now), hasConversation: d.ConversationID != "",
	}
	e.investigation = recordTarget{conversation: d.ConversationID, run: d.RunID, chatTitle: e.title}
	who := cmp.Or(duty.assistant, "an assistant")
	switch d.Disposition {
	case runtime.EventUnmatched:
		e.status, e.look = "No rule matched", lookStopped
	case runtime.EventDuplicate:
		e.status, e.look = "Repeated, already investigated", lookStopped
	case runtime.EventRefused:
		e.status, e.look = refusedEvent(d.Reason, place)
	case runtime.EventMatched:
		e.status, e.look = "Starting", lookRunning
		if now.Sub(d.DeliveredAt) > admissionGrace {
			e.status, e.look = "Not started, the delivery was interrupted", lookFailed
		}
	default:
		e.status, e.look = investigated(duty.work[d.TriggerID], who)
	}
	return e
}

func investigated(w runtime.AssistantWork, who string) (string, recordLook) {
	switch {
	case w.Outcome == outcomeCompleted:
		return "Investigated by " + who, lookDone
	case w.Live:
		return who + " is investigating", lookRunning
	case w.Outcome == "failed":
		return "The investigation failed", lookFailed
	case w.Outcome == "cancelled" || w.Outcome == "stopped":
		return "The investigation was stopped", lookStopped
	}
	return "The investigation has no recorded outcome", lookStopped
}

func refusedEvent(reason, place string) (string, recordLook) {
	switch reason {
	case "workspace_busy":
		return "Not started, " + place + " was busy. Send the event again to retry", lookQuiet
	case "responsibility_ended":
		return "Not started, the responsibility ended", lookStopped
	case "rule_removed":
		return "Not started, the rule was removed", lookStopped
	case "event_changed":
		return "Refused, it reuses the key of a different event", lookFailed
	case "cancelled":
		return "Not started, the delivery was stopped", lookStopped
	}
	return "Not started, the runtime refused the work", lookFailed
}

func sourceName(source string) string {
	switch source {
	case sourceCI:
		return "CI webhook"
	case runtime.EventSourceJob:
		return "Build job"
	}
	return source + " webhook"
}

func eventTitle(kind, subject string) string {
	title := kind
	if kind == runtime.EventBuildFailed {
		title = "Build failed"
	}
	if subject != "" {
		title += " on " + subject
	}
	return title
}

func ruleTitle(kind, subject string) string {
	title := "When " + kind + " happens"
	if kind == runtime.EventBuildFailed {
		title = "When a build fails"
	}
	if subject != "" {
		title += " on " + subject
	}
	return title
}

// eventTitles names the untitled conversations of a workspace after the events
// that started them. Without them they only keep their plain title.
func (b *backend) eventTitles(ctx context.Context, workspace string) map[string]string {
	deliveries, err := b.runtime(workspace).EventDeliveries(ctx, runtime.MaxEventDeliveries)
	if err != nil {
		return nil
	}
	titles := map[string]string{}
	for _, d := range deliveries {
		if d.ConversationID != "" {
			titles[d.ConversationID] = eventTitle(d.Kind, d.Subject)
		}
	}
	return titles
}

// eventOf finds the event that started a conversation.
func (b *backend) eventOf(ctx context.Context, l link) (automationEvent, error) {
	if l.host != "" || l.assistant != "" || l.workRun != "" || l.conversation == "" {
		return automationEvent{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	if info, err := os.Stat(l.workspace); err != nil || !info.IsDir() {
		return automationEvent{}, nil
	}
	deliveries, err := b.runtime(l.workspace).EventDeliveries(ctx, runtime.MaxEventDeliveries)
	if err != nil {
		return automationEvent{}, err
	}
	i := slices.IndexFunc(deliveries, func(d runtime.EventDelivery) bool {
		return d.ConversationID == l.conversation && d.Disposition != runtime.EventDuplicate
	})
	if i < 0 {
		return automationEvent{}, nil
	}
	duties, err := b.assigned(ctx)
	if err != nil {
		return automationEvent{}, err
	}
	e := eventRecord(deliveries[i], duties[deliveries[i].ResponsibilityID], b.placeName(ctx, l.workspace), time.Now())
	e.investigation.workspace = l.workspace
	return e, nil
}

func (a *app) refreshAutomations() {
	p := a.current.Peek().automations
	if p == nil || a.ui == nil {
		return
	}
	p.request++
	request, back, projects := p.request, a.back, slices.Clone(a.projects.Peek())
	p.loading.Set(true)
	go func() {
		view, err := back.automations(a.ctx, projects)
		if a.ctx.Err() != nil {
			return
		}
		a.ui.Post(func() {
			if request != p.request {
				return
			}
			p.loading.Set(false)
			p.take(view, err)
			a.ui.After(p.wait(), func() {
				if request == p.request && a.current.Peek().automations == p {
					a.refreshAutomations()
				}
			})
		})
	}()
}

func (p *automationsPage) take(view automationsRead, err error) {
	if err != nil {
		p.problem.Set("Could not read automations: " + err.Error())
		return
	}
	p.problem.Set("")
	if len(view.problems) > 0 {
		p.problem.Set("Could not read all projects. " + strings.Join(view.problems, "; "))
	}
	p.known.Set(true)
	p.rules.Set(view.rules)
	p.events.Set(view.events)
	p.targets.Set(view.targets)
}

func (p *automationsPage) wait() time.Duration {
	if slices.ContainsFunc(p.events.Peek(), func(e automationEvent) bool { return e.look == lookRunning }) {
		return automationsBusy
	}
	return automationsIdle
}

func (a *app) removeRule(r automationRule) {
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, readTimeout)
		defer cancel()
		err := a.back.runtime(r.workspace).RemoveEventRule(ctx, r.id)
		a.ui.Post(func() {
			if err != nil {
				a.notice.Set("Could not remove the rule: " + err.Error())
			}
			a.refreshAutomations()
		})
	}()
}

type ruleForm struct {
	ci, jobs                *ui.Signal[bool]
	others, subject, target *ui.Signal[string]
	problem                 *ui.Signal[string]
	saving                  *ui.Signal[bool]
}

func newRuleForm(targets []ruleTarget) *ruleForm {
	first := ""
	if len(targets) > 0 {
		first = targets[0].id
	}
	return &ruleForm{
		ci: ui.NewSignal(true), jobs: ui.NewSignal(true), others: ui.NewSignal(""), subject: ui.NewSignal(""),
		target: ui.NewSignal(first), problem: ui.NewSignal(""), saving: ui.NewSignal(false),
	}
}

func (f *ruleForm) sources() []string {
	var out []string
	if f.ci.Peek() {
		out = append(out, sourceCI)
	}
	if f.jobs.Peek() {
		out = append(out, runtime.EventSourceJob)
	}
	for name := range strings.SplitSeq(f.others.Peek(), ",") {
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func (a *app) addRule(p *automationsPage, f *ruleForm) {
	targets := p.targets.Peek()
	at := slices.IndexFunc(targets, func(t ruleTarget) bool { return t.id == f.target.Peek() })
	sources := f.sources()
	switch {
	case f.saving.Peek():
		return
	case at < 0:
		f.problem.Set("Choose a responsibility")
		return
	case len(sources) == 0:
		f.problem.Set("Choose at least one source")
		return
	}
	f.problem.Set("")
	f.saving.Set(true)
	target := targets[at]
	options := runtime.EventRuleOptions{Sources: sources, Kind: runtime.EventBuildFailed, Subject: strings.TrimSpace(f.subject.Peek())}
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, readTimeout)
		defer cancel()
		_, err := a.back.runtime(target.workspace).AddEventRule(ctx, target.id, options)
		a.ui.Post(func() {
			f.saving.Set(false)
			if err != nil {
				f.problem.Set("Could not add the rule: " + err.Error())
				return
			}
			p.adding.Set(false)
			a.refreshAutomations()
		})
	}()
}

func (a *app) openInvestigation(p *automationsPage, e automationEvent) {
	a.visit++
	visit := a.visit
	p.opening.Set(e.id)
	p.missed.Set(eventMiss{})
	go func() {
		found, err := a.back.findRecord(a.ctx, e.investigation)
		if a.ctx.Err() != nil {
			return
		}
		a.ui.Post(func() {
			if visit != a.visit {
				return
			}
			p.opening.Set(0)
			if err != nil {
				p.missed.Set(eventMiss{e.id, err.Error()})
				return
			}
			a.goToRecord(e.investigation, found)
			a.refresh()
		})
	}()
}

func (a *app) showEvent(e automationEvent) {
	p := a.automations.automations
	p.chosen.Set(e.id)
	p.whole.Set(true)
	a.show(a.automations)
}

func (a *app) takeEvent(c *chat, e automationEvent) {
	if e.id == 0 {
		return
	}
	c.event.Set(e)
	if title := c.title.Peek(); title == "" || title == untitledChat {
		c.title.Set(e.title)
	}
}

// followEvent reads a chat again while its investigation goes on. Whoever
// received the event owns that run, so no host of this app reports on it.
func (a *app) followEvent(c *chat) {
	e, turns := c.event.Peek(), c.turns.Peek()
	at := slices.IndexFunc(turns, func(t *turn) bool { return t.runID == e.investigation.run })
	if e.id == 0 || at < 0 || turns[at].outcome.Peek() != outcomeUnfinished {
		return
	}
	t, live := turns[at], e.look == lookRunning
	if live {
		t.started = a.ui.Now().Add(-time.Since(t.sent))
		a.now.Set(a.ui.Now())
	}
	t.done.Set(!live)
	if !live || c.following {
		return
	}
	c.following = true
	a.ui.After(automationsBusy, func() {
		c.following = false
		if c.live.Peek() == nil {
			a.load(c)
		}
	})
}
