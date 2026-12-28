package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/remote"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// hostPoll is longer than for this Mac: each read carries whole chats over the
// network.
const hostPoll = 30 * time.Second

type hostConfig struct {
	Address string `json:"address"`
	Name    string `json:"name,omitempty"`
	// Model is the one of ordinary chats on the host.
	Model modelChoice `json:"chat_model,omitzero"`
}

// credentials keeps the enrollments of paired hosts by address. Its methods
// may wait for the user.
type credentials interface {
	Get(address string) ([]byte, error)
	Set(address string, secret []byte) error
	Delete(address string) error
}

type hostState int

const (
	hostConnecting hostState = iota
	hostReady
	hostLocked  // its credential could not be read
	hostOffline // it does not answer
)

// pairedHost is another runtime whose assistants and chats this Mac may use.
type pairedHost struct {
	address string
	name    *ui.Signal[string]
	state   *ui.Signal[hostState]
	problem *ui.Signal[string]
	client  *client.Client // nil until its credential was read
	poll    assistantRead
	site    runtimeSite
	threads []projectThread
	watch   threadWatch
	choice  *ui.Signal[modelChoice]
	removed bool
}

func newHost(c hostConfig) *pairedHost {
	return &pairedHost{address: c.Address, name: ui.NewSignal(c.Name), state: ui.NewSignal(hostConnecting), problem: ui.NewSignal(""), site: newSite(), choice: ui.NewSignal(c.Model)}
}

func (h *pairedHost) title() string {
	if name := h.name.Get(); name != "" {
		return name
	}
	return h.address
}

func (a *app) host(address string) *pairedHost {
	hosts := a.hosts.Peek()
	if i := slices.IndexFunc(hosts, func(h *pairedHost) bool { return h.address == address }); i >= 0 {
		return hosts[i]
	}
	return nil
}

// connect reads the credential of a host, which may ask the user, and lists its
// assistants.
func (a *app) connect(h *pairedHost) {
	h.state.Set(hostConnecting)
	h.problem.Set("")
	go func() {
		c, err := openHost(a.credentials, h.address)
		a.ui.Post(func() {
			if h.removed {
				return
			}
			if err != nil {
				h.state.Set(hostLocked)
				h.problem.Set(err.Error())
				return
			}
			h.client = c
			a.refreshHost(h, false)
			a.refreshSite(h)
		})
	}()
}

func openHost(store credentials, address string) (*client.Client, error) {
	if store == nil {
		return nil, errors.New("this Mac has no place to keep credentials")
	}
	data, err := store.Get(address)
	if err != nil {
		return nil, fmt.Errorf("could not read the credential from your Keychain: %w", err)
	}
	var e remote.Enrollment
	if json.Unmarshal(data, &e) != nil || e.Address != address {
		return nil, errors.New("the saved credential is not usable; remove the host and pair it again")
	}
	c, err := client.NewRemote("https://"+address, e)
	if err != nil {
		return nil, errors.New("the saved credential is incomplete; remove the host and pair it again")
	}
	return c, nil
}

func (a *app) pollHosts() {
	for _, h := range a.hosts.Peek() {
		if h.client != nil {
			a.refreshHost(h, false)
		}
	}
	a.refreshSites()
	a.ui.After(hostPoll, a.pollHosts)
}

func (a *app) refreshHost(h *pairedHost, urgent bool) {
	if h.client == nil || !h.poll.start(urgent) {
		return
	}
	c := h.client
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, readTimeout)
		defer cancel()
		view, err := c.Assistants(ctx)
		if a.ctx.Err() != nil {
			return
		}
		a.ui.Post(func() {
			if h.removed {
				return
			}
			if h.poll.superseded() {
				a.refreshHost(h, false)
				return
			}
			h.poll.done(err)
			switch {
			case h.client != c:
			case err != nil:
				if h.state.Peek() == hostConnecting || h.poll.failures >= 2 || refused(err) {
					h.state.Set(hostOffline)
				}
				h.problem.Set(hostProblem(err))
			default:
				h.state.Set(hostReady)
				h.problem.Set("")
				a.takeAssistants(h.address, view.Assistants)
			}
		})
	}()
}

func hostProblem(err error) string {
	switch {
	case client.IsCode(err, "revoked"), client.IsCode(err, "unauthenticated"):
		return "The host no longer accepts this Mac. Remove it here, then pair it again."
	case errors.Is(err, context.DeadlineExceeded):
		return "The host did not answer in time."
	default:
		return err.Error()
	}
}

func (a *app) saveHosts() {
	a.cfg.Hosts = []hostConfig{}
	for _, h := range a.hosts.Peek() {
		a.cfg.Hosts = append(a.cfg.Hosts, hostConfig{Address: h.address, Name: strings.TrimSpace(h.name.Peek()), Model: h.choice.Peek()})
	}
	a.save()
}

// pair uses up a single-use invitation and keeps the credential it returns.
func (a *app) pair(text, name string, done func(error)) {
	invitation, err := remote.ParseInvitation(strings.TrimSpace(text))
	if err != nil {
		done(err)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, callTimeout)
		defer cancel()
		enrollment, redeemErr := invitation.Redeem(ctx)
		if redeemErr == nil {
			redeemErr = a.keep(enrollment, invitation.SomaKey)
		}
		a.ui.Post(func() {
			if redeemErr != nil {
				done(redeemErr)
				return
			}
			if old := a.host(enrollment.Address); old != nil {
				a.forget(old)
			}
			h := newHost(hostConfig{Address: enrollment.Address, Name: strings.TrimSpace(name)})
			a.hosts.Set(append(slices.Clone(a.hosts.Peek()), h))
			a.saveHosts()
			a.connect(h)
			done(nil)
		})
	}()
}

func (a *app) keep(e remote.Enrollment, somaKey string) error {
	if a.credentials == nil {
		return errors.New("this Mac has no place to keep credentials")
	}
	data, err := json.Marshal(struct {
		remote.Enrollment
		SomaKey string `json:"soma_key,omitempty"`
	}{e, somaKey})
	if err == nil {
		err = a.credentials.Set(e.Address, data)
	}
	if err != nil {
		return fmt.Errorf("the host enrolled this Mac as %s, but the credential could not be kept: %w. On the host, revoke that name and invite this Mac again", e.Name, err)
	}
	return nil
}

// forget drops a host from the app, without its credential.
func (a *app) forget(h *pairedHost) {
	h.removed = true
	if h.client != nil {
		h.client.CloseIdleConnections()
	}
	a.hosts.Set(slices.DeleteFunc(slices.Clone(a.hosts.Peek()), func(x *pairedHost) bool { return x == h }))
	a.assistants.Set(slices.DeleteFunc(slices.Clone(a.assistants.Peek()), func(x assistant) bool { return x.Host == h.address }))
	for key, c := range a.helpers {
		if c.host != h.address {
			continue
		}
		if a.current.Peek() == c {
			a.newChat()
		}
		if a.menu.chat == c {
			a.menu.chat = nil
		}
		delete(a.helpers, key)
		delete(a.faces, key)
	}
	for key, c := range a.chats {
		if c.host == h.address {
			if a.current.Peek() == c {
				a.newChat()
			}
			delete(a.chats, key)
		}
	}
	a.showThreads()
	a.refreshTray()
}

func (a *app) removeHost(h *pairedHost) {
	go func() {
		err := a.credentials.Delete(h.address)
		a.ui.Post(func() {
			if err != nil {
				h.problem.Set("Could not delete the credential: " + err.Error())
				return
			}
			a.forget(h)
			a.saveHosts()
		})
	}()
}

// hostRow stands for a paired host while none of its assistants can be listed.
func (a *app) hostRow(h *pairedHost) {
	ui.Show(func() bool {
		return h.state.Get() != hostReady && !slices.ContainsFunc(a.assistants.Get(), func(x assistant) bool { return x.Host == h.address })
	}, func() {
		ui.Row().Label(func() string { return "Connect to " + h.title() }).Tooltip(h.problem).Style(styleRow, s.TextColor(colMuted)).OnClick(func() { a.connect(h) }).Children(func() {
			iconView(iconServer, colText).Style(square(16))
			ui.Text(h.title).Style(styleRowText)
			ui.Text(func() string {
				return map[hostState]string{hostConnecting: "Connecting", hostLocked: "Allow access", hostOffline: "Offline"}[h.state.Get()]
			}).Style(s.FontSize(12), s.TextColor(colFaint))
		})
	})
}

// openHostedWork reads work an assistant did in a project of its host. This Mac
// cannot continue it.
func (a *app) openHostedWork(from *chat, w runtime.ProjectWorkItem) {
	key := from.key + "/work/" + w.RunID
	c := a.chats[key]
	if c == nil {
		c = newChat()
		c.host, c.workOf, c.workRun = from.host, from.assistant, w.RunID
		c.id.Set(w.ConversationID)
		c.title.Set(w.ProjectName)
		a.chats[key] = c
	}
	a.show(c)
	a.load(c)
}
