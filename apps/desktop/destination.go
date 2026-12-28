package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"path"
	"reflect"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	thisMac      = "This Mac"
	machineLocal = "local"
)

// destination says which runtime owns a chat and where its tools act. The names
// are the last ones known, which keep a missing choice readable.
type destination struct {
	Host     string `json:"host,omitempty"` // the address of a paired host, "" for this Mac
	HostName string `json:"host_name,omitempty"`
	// Machine is "" to leave the choice to the runtime, local for the
	// runtime's own computer, or an exact COMPUTER/WORKSPACE.
	Machine     string `json:"machine,omitempty"`
	MachineName string `json:"machine_name,omitempty"`
}

func (d destination) same(other destination) bool {
	return d.Host == other.Host && d.Machine == other.Machine
}

// onComputer reports whether tools act on a paired Computer.
func (d destination) onComputer() bool { return d.Machine != "" && d.Machine != machineLocal }

// runtimeSite is what one runtime says about where its chats can work.
type runtimeSite struct {
	info           *ui.Signal[siteInfo]
	reading, again bool
}

type siteInfo struct {
	locals        []wire.HostInfo
	version       string
	updatePending bool
	workspace     string // the folder a paired host serves, a path on that host
	machines      []runtime.SessionMachine
	known         bool // the machines were read
	problem       string
}

func newSite() runtimeSite {
	return runtimeSite{info: ui.NewSignalFunc(siteInfo{}, func(x, y siteInfo) bool { return reflect.DeepEqual(x, y) })}
}

// ordinary reports whether c is a chat of its own rather than an assistant's,
// a side chat or a page.
func (c *chat) ordinary() bool {
	return c.assistant == "" && c.workOf == "" && c.workRun == "" && c.side == nil && c.page == nil && c.records == nil && c.automations == nil
}

// projectKey names the project whose default applies to a new chat.
func (a *app) projectKey(c *chat) string {
	if c.place != nil {
		return c.place.project
	}
	return cmp.Or(c.workspace, a.project.Get())
}

// defaultDestination is the one of the project, else the one of this Mac.
func (a *app) defaultDestination(project string) destination {
	defaults := a.destinations.Get()
	if d, ok := defaults[project]; ok {
		return d
	}
	return defaults[""]
}

// destinationOf follows where c works, or would work if it were sent now. A
// saved chat keeps its place whatever the defaults become.
func (a *app) destinationOf(c *chat) destination {
	if !c.ordinary() || c.id.Get() != "" {
		return destination{Host: c.host, Machine: c.machine.Get()}
	}
	if d := c.override.Get(); d != nil {
		return *d
	}
	return a.inheritedDestination(c)
}

func (a *app) inheritedDestination(c *chat) destination {
	d := a.defaultDestination(a.projectKey(c))
	if c.place != nil && d.Host != "" {
		return destination{} // the user picked a checkout of this Mac
	}
	return d
}

func (a *app) destinationNow(c *chat) destination {
	return ui.Untrack(func() destination { return a.destinationOf(c) })
}

// setDefaultDestination saves a default. A nil one makes a project follow the
// default of this Mac again.
func (a *app) setDefaultDestination(project string, d *destination) {
	defaults := maps.Clone(a.destinations.Peek())
	if defaults == nil {
		defaults = map[string]destination{}
	}
	if d == nil {
		delete(defaults, project)
	} else {
		defaults[project] = *d
	}
	a.destinations.Set(defaults)
	a.cfg.Destinations = defaults
	a.save()
}

func (a *app) hostNamed(address, saved string) string {
	if address == "" {
		return thisMac
	}
	hosts := a.hosts.Get()
	at := slices.IndexFunc(hosts, func(h *pairedHost) bool { return h.address == address })
	if at < 0 {
		return cmp.Or(saved, address)
	}
	title := hosts[at].title()
	for i, h := range hosts {
		if i != at && h.title() == title {
			return title + " (" + address + ")"
		}
	}
	return title
}

func (a *app) siteOf(host string) (*runtimeSite, bool) {
	if host == "" {
		return &a.site, true
	}
	hosts := a.hosts.Get()
	if at := slices.IndexFunc(hosts, func(h *pairedHost) bool { return h.address == host }); at >= 0 {
		return &hosts[at].site, true
	}
	return nil, false
}

func (a *app) siteInfo(host string) siteInfo {
	if site, ok := a.siteOf(host); ok {
		return site.info.Get()
	}
	return siteInfo{}
}

func machineSelector(m runtime.SessionMachine) string { return m.ID + "/" + m.Workspace }

// computerName tells Computers that share a name apart by their IDs.
func computerName(machines []runtime.SessionMachine, m runtime.SessionMachine) string {
	if slices.ContainsFunc(machines, func(x runtime.SessionMachine) bool { return x.ID != m.ID && x.Name == m.Name }) {
		return m.Name + " (" + m.ID[max(0, len(m.ID)-6):] + ")"
	}
	return cmp.Or(m.Name, m.ID)
}

func (a *app) machineNamed(d destination) string {
	id, workspace, _ := strings.Cut(d.Machine, "/")
	machines := a.siteInfo(d.Host).machines
	if at := slices.IndexFunc(machines, func(m runtime.SessionMachine) bool { return m.ID == id }); at >= 0 {
		return computerName(machines, machines[at]) + " · " + workspace
	}
	return cmp.Or(d.MachineName, d.Machine)
}

func (a *app) named(d destination) destination {
	if d.Host != "" {
		d.HostName = a.hostNamed(d.Host, d.HostName)
	}
	if d.onComputer() {
		d.MachineName = a.machineNamed(d)
	}
	return d
}

func (a *app) destinationText(d destination) string {
	name := a.hostNamed(d.Host, d.HostName)
	switch {
	case d.Machine == machineLocal:
		return name + " only"
	case d.onComputer():
		return name + " → " + a.machineNamed(d)
	}
	return name
}

func (a *app) destinationHint(d destination) string {
	name := a.hostNamed(d.Host, d.HostName)
	where := "Tools run there, and on its paired Computers when needed."
	switch {
	case d.Machine == machineLocal:
		where = "Tools run only there."
	case d.onComputer():
		where = "Tools run only on " + a.machineNamed(d) + "."
	}
	return "The chat lives on " + name + ". " + where
}

// machineProblem says why the chosen Computer cannot be used now, as far as its
// runtime told. The runtime checks again before any work starts.
func (a *app) machineProblem(d destination) string {
	info := a.siteInfo(d.Host)
	if !d.onComputer() || !info.known {
		return ""
	}
	id, _, _ := strings.Cut(d.Machine, "/")
	paired := false
	for _, m := range info.machines {
		if m.Connected && machineSelector(m) == d.Machine {
			return ""
		}
		if m.ID == id {
			paired = true
			if !m.Connected {
				return "is not connected"
			}
		}
	}
	if paired {
		return "no longer offers this workspace"
	}
	return "is no longer paired with " + a.hostNamed(d.Host, d.HostName)
}

// destinationProblem warns before sending.
func (a *app) destinationProblem(c *chat) string {
	if !c.ordinary() {
		return ""
	}
	d := a.destinationOf(c)
	if problem := a.unsendable(c, d, len(c.files.Get())); problem != "" {
		return problem
	}
	if d.Host != "" {
		hosts := a.hosts.Get()
		at := slices.IndexFunc(hosts, func(h *pairedHost) bool { return h.address == d.Host })
		switch hosts[at].state.Get() {
		case hostOffline:
			return a.hostNamed(d.Host, d.HostName) + " does not answer."
		case hostLocked:
			return "This Mac cannot read its credential for " + a.hostNamed(d.Host, d.HostName) + "."
		case hostConnecting, hostReady:
		}
	}
	if problem := a.machineProblem(d); problem != "" {
		return a.machineNamed(d) + " " + problem + "."
	}
	return ""
}

// unsendable says why a message of c must not be sent to d at all.
func (a *app) unsendable(c *chat, d destination, files int) string {
	name := a.hostNamed(d.Host, d.HostName)
	if _, ok := a.siteOf(d.Host); !ok {
		if c.id.Get() == "" {
			return name + " is no longer paired with this Mac. Choose where this chat should live."
		}
		return name + " is no longer paired with this Mac. Pair it again in Settings to continue this chat."
	}
	if files > 0 && d.Host != "" {
		return "Attachments are not supported in ordinary chats on a paired runtime. Remove them to send this message."
	}
	return ""
}

// refusal is unsendable for the moment of sending. It never sends to a folder
// that was not shown.
func (a *app) refusal(c *chat, files int) string {
	return ui.Untrack(func() string {
		if !c.ordinary() {
			return ""
		}
		d := a.destinationOf(c)
		if problem := a.unsendable(c, d, files); problem != "" {
			return problem
		}
		if d.Host != "" && c.id.Get() == "" && a.siteInfo(d.Host).workspace == "" {
			a.refreshSite(a.host(d.Host))
			return a.hostNamed(d.Host, d.HostName) + " has not said which folder it works in yet. Send again once it is shown."
		}
		return ""
	})
}

// elsewhere names the place of a chat whose files are not on this Mac.
func (a *app) elsewhere(c *chat) string {
	if !c.ordinary() {
		return ""
	}
	d := a.destinationOf(c)
	switch {
	case d.onComputer():
		return a.machineNamed(d)
	case d.Host != "":
		return a.hostNamed(d.Host, d.HostName)
	}
	return ""
}

func (a *app) filesElsewhere(c *chat) string {
	return ui.Untrack(func() string { return a.elsewhere(c) })
}

// remoteBase is the last part of a path on another computer.
func remoteBase(dir string) string {
	if dir == "" {
		return ""
	}
	return path.Base(dir)
}

func (a *app) refreshSites() {
	a.refreshSite(nil)
	for _, h := range a.hosts.Peek() {
		a.refreshSite(h)
	}
}

// refreshSite reads where chats of a paired host, or of this Mac for nil, can
// work, and the saved chats of the host.
func (a *app) refreshSite(h *pairedHost) {
	site := &a.site
	if h != nil {
		if site = &h.site; h.client == nil {
			return
		}
	}
	if site.reading {
		site.again = true
		return
	}
	site.reading = true
	var c *client.Client
	if h != nil {
		c = h.client
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, readTimeout)
		defer cancel()
		read := a.back.readSite(ctx, c)
		if a.ctx.Err() != nil {
			return
		}
		a.ui.Post(func() {
			site.reading = false
			if h == nil || !h.removed && h.client == c {
				a.takeSite(h, site, read)
			}
			if site.again {
				site.again = false
				a.refreshSite(h)
			}
		})
	}()
}

type siteRead struct {
	siteInfo
	threads                   []projectThread
	infoErr, listErr, chatErr error
}

func (b *backend) readSite(ctx context.Context, c *client.Client) siteRead {
	var read siteRead
	if c == nil {
		read.machines, read.listErr = b.runtime(b.home).SessionMachines(ctx)
		read.locals = client.LocalHosts(ctx, b.dataDir)
		return read
	}
	info, err := c.Host(ctx)
	if err != nil {
		read.infoErr = err
		return read
	}
	if info.Durable {
		read.workspace = info.Workspace
	}
	read.version, read.updatePending = info.Version, info.UpdatePending
	read.machines, read.listErr = c.SessionMachines(ctx)
	view, err := c.ProjectThreads(ctx)
	read.chatErr = err
	for _, t := range view.Threads {
		if t.Workspace == info.Workspace {
			read.threads = append(read.threads, projectThread{ThreadItem: t.ThreadItem})
		}
	}
	return read
}

func (a *app) takeSite(h *pairedHost, site *runtimeSite, read siteRead) {
	if read.infoErr != nil {
		info := site.info.Peek()
		info.version, info.updatePending = "", false
		info.problem = "It does not answer: " + hostProblem(read.infoErr)
		site.info.Set(info)
		return
	}
	info := read.siteInfo
	var refusal *client.Error
	switch {
	case read.listErr == nil:
		info.known = true
	case errors.As(read.listErr, &refusal) && refusal.Status == http.StatusNotFound:
		info.problem = "Its version of Callosum cannot list Computers. Update it to choose one."
	default:
		info.machines = site.info.Peek().machines
		info.problem = "Could not list its Computers: " + hostProblem(read.listErr)
	}
	site.info.Set(info)
	if h == nil || read.chatErr != nil {
		return
	}
	for i := range read.threads {
		read.threads[i].Host = h.address
	}
	h.threads = read.threads
	a.showThreads()
	a.noteEnded(&h.watch, h.watch.take([]string{read.workspace}, read.threads, func(t projectThread) string { return t.Workspace }))
}

// showThreads lists the chats of this Mac and of its paired hosts together.
func (a *app) showThreads() {
	all := slices.Clone(a.localThreads)
	for _, h := range a.hosts.Peek() {
		all = append(all, h.threads...)
	}
	slices.SortStableFunc(all, func(x, y projectThread) int {
		return cmp.Or(y.Updated.Compare(x.Updated), cmp.Compare(x.key(), y.key()))
	})
	a.threads.Set(all)
	for _, t := range all {
		if c := a.chats[t.key()]; c != nil {
			c.title.Set(t.Title)
		}
	}
	a.openClicked()
}

// key names a chat among those of all runtimes.
func (t projectThread) key() string { return chatKey(t.Host, t.ID) }

func chatKey(host, id string) string {
	if host == "" {
		return id
	}
	return host + "/" + id
}

// checkServed makes sure that a paired host still works in the folder shown.
func (a *app) checkServed(c *client.Client, l link) error {
	ctx, cancel := context.WithTimeout(a.ctx, readTimeout)
	defer cancel()
	info, err := c.Host(ctx)
	switch {
	case err != nil:
		return err
	case !info.Durable || info.Workspace == "":
		return errors.New("that runtime keeps no saved chats")
	case info.Workspace != l.served:
		return fmt.Errorf("that runtime now works in %s, not in %s", info.Workspace, l.served)
	}
	return nil
}
