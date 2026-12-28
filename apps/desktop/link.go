package main

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const uploadTimeout = 10 * time.Minute

// link says which runtime owns a chat. It is a copy that other goroutines may
// use. Nothing sent to a paired host ever falls back to this Mac.
type link struct {
	host   string // "" for this Mac
	remote *client.Client
	// workspace is the one whose host runs a chat of this Mac, and conversation
	// may have been placed there from another one. Assistants' main chats belong
	// to the host of the home directory.
	workspace, conversation string
	assistant               string
	workRun                 string // project work of a hosted assistant
	// served is the folder the paired host of an ordinary chat works in, and
	// machine where the tools of a new one act. A saved one keeps its own.
	served, machine string
	// project and identity name the checkout chosen in a project overview,
	// which must still be the same one when work starts.
	project, identity string
}

func (a *app) link(c *chat) link {
	l := link{host: c.host, assistant: cmp.Or(c.assistant, c.workOf), workRun: c.workRun}
	if c.ordinary() {
		l.conversation, l.served = c.id.Peek(), c.served
		if l.conversation == "" {
			d := a.destinationNow(c)
			l.host, l.machine = d.Host, d.Machine
		}
	}
	switch {
	case l.host != "":
		if h := a.host(l.host); h != nil {
			l.remote = h.client
			l.served = cmp.Or(l.served, h.site.info.Peek().workspace)
		}
	case c.assistant != "":
		l.workspace = a.back.home
	default:
		l.workspace, l.conversation = cmp.Or(c.workspace, a.project.Peek()), c.id.Peek()
		if c.place != nil {
			l.project, l.identity = c.place.project, c.place.identity
		}
	}
	return l
}

var errNotConnected = errors.New("this Mac is not connected to that runtime")

// reach returns a client for the owner of a chat, which may not answer.
func (a *app) reach(l link) (*client.Client, error) {
	if l.host == "" {
		c, _, err := a.back.host(a.ctx, l.workspace, l.conversation)
		return c, err
	}
	if l.remote == nil {
		return nil, errNotConnected
	}
	return l.remote, nil
}

// ready is reach for a new message: a host of this Mac is started if needed.
func (a *app) ready(l link) (c *client.Client, owner string, err error) {
	if l.host == "" {
		if err = a.sameCheckout(l); err != nil {
			return nil, "", err
		}
		if c, owner, err = a.back.ready(a.ctx, l.workspace, l.conversation); err != nil {
			return nil, "", err
		}
		if err = a.sameCheckout(l); err != nil { // starting a host takes a while
			c.CloseIdleConnections()
			return nil, "", err
		}
		return c, owner, nil
	}
	if c, err = a.reach(l); err != nil || l.assistant != "" {
		return c, "", err
	}
	return c, l.served, a.checkServed(c, l)
}

func (a *app) sameCheckout(l link) error {
	if l.project == "" {
		return nil
	}
	_, err := a.back.checkout(a.ctx, l.project, l.workspace, l.identity)
	return err
}

func (a *app) read(l link) (runtime.ConversationView, error) {
	if l.host == "" {
		if l.assistant != "" {
			return a.back.assistantConversation(a.ctx, l.assistant)
		}
		if l.project != "" {
			return a.back.savedSession(a.ctx, l.conversation)
		}
		return a.back.conversation(a.ctx, l.workspace, l.conversation)
	}
	c, err := a.reach(l)
	if err != nil {
		return runtime.ConversationView{}, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, callTimeout)
	defer cancel()
	if l.workRun != "" {
		return c.AssistantProjectTurns(ctx, l.assistant, l.workRun)
	}
	if l.assistant == "" {
		return c.Thread(ctx, l.conversation)
	}
	return c.AssistantChat(ctx, l.assistant)
}

func (a *app) catalogOf(l link, workspace string) runtime.ModelCatalog {
	if l.host == "" {
		return a.back.models(a.ctx, workspace)
	}
	c, err := a.reach(l)
	if err != nil {
		return runtime.ModelCatalog{Version: 1, Error: err.Error()}
	}
	ctx, cancel := context.WithTimeout(a.ctx, callTimeout)
	defer cancel()
	catalog, err := c.Models(ctx)
	if err != nil {
		return runtime.ModelCatalog{Version: 1, Error: err.Error()}
	}
	return catalog
}

func (a *app) send(c *client.Client, l link, req wire.StartRequest) (wire.StartResponse, error) {
	if l.host != "" && l.assistant != "" {
		return a.sendRemote(c, l, req)
	}
	ctx, cancel := context.WithTimeout(a.ctx, callTimeout)
	defer cancel()
	if l.assistant == "" {
		return c.Start(ctx, req)
	}
	return c.LocalChat(ctx, wire.LocalChatRequest{
		RequestID: req.RequestID, AssistantID: l.assistant, Prompt: req.Prompt, Attachments: req.Attachments,
		Upstream: req.Upstream, Model: req.Model, Effort: req.Effort, Workspace: req.Workspace, Questions: true,
	})
}

// sendRemote uploads copies of the files: the host cannot read this Mac's.
func (a *app) sendRemote(c *client.Client, l link, req wire.StartRequest) (wire.StartResponse, error) {
	files, err := attachment.Read(req.Attachments)
	if err != nil {
		return wire.StartResponse{}, errors.Join(errNothingSent, err)
	}
	limit := callTimeout
	if len(files) > 0 {
		limit = uploadTimeout
	}
	ctx, cancel := context.WithTimeout(a.ctx, limit)
	defer cancel()
	return c.SendAssistantChat(ctx, l.assistant, wire.AssistantChatRequest{
		RequestID: req.RequestID, Prompt: req.Prompt, Upstream: req.Upstream, Model: req.Model, Effort: req.Effort,
	}, files...)
}

func (a *app) onHost(l link, call func(context.Context, *client.Client) error) error {
	c, err := a.reach(l)
	if err != nil {
		return err
	}
	defer c.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(a.ctx, callTimeout)
	defer cancel()
	return call(ctx, c)
}

func (a *app) backgroundCommands(l link, view runtime.ConversationView) []wire.CommandPreview {
	if l.host != "" || len(view.Turns) == 0 {
		return nil
	}
	last := view.Turns[len(view.Turns)-1]
	if last.Progress == nil || (last.Progress.Tool != "shell" && last.Progress.Tool != "computer_shell") {
		return nil
	}
	ctx, cancel := context.WithTimeout(a.ctx, time.Second)
	defer cancel()
	host, _, err := a.back.host(ctx, a.back.home, "")
	if err != nil {
		return nil
	}
	defer host.CloseIdleConnections()
	commands, _ := host.LocalCommands(ctx, last.RunID)
	return commands
}
