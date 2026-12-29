package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

type assistantEditor struct {
	item  assistant
	owner string
	tab   *ui.Signal[string]
	assistantOperation
	draft *ui.Signal[*assistantDraft]
}

type assistantDraft struct {
	profile                runtime.AssistantProfileView
	profileProblem         string
	instructions, memory   *ui.Signal[string]
	selected               *ui.Signal[[]string]
	savedMemory            runtime.MemoryItem
	avatar                 runtime.AvatarItem
	shape, material, color *ui.Signal[string]
	projects               []runtime.ProjectItem
	projectProblem         string
	assigned               *ui.Signal[[]string]
}

func (a *app) assistantOwner(item assistant) string {
	if item.Host == "" {
		return "This Mac"
	}
	if h := a.host(item.Host); h != nil {
		return h.title()
	}
	return item.Host
}

func (a *app) configureAssistant(item assistant) {
	p := &assistantEditor{
		item: item, owner: a.assistantOwner(item), tab: ui.NewSignal("Profile"),
		assistantOperation: newAssistantOperation(),
		draft:              ui.NewSignal[*assistantDraft](nil),
	}
	a.editingAssistant.Set(p)
	if a.settings.Peek() != "assistants" {
		a.openSettings("assistants")
	}
	p.load(a)
}

type assistantStore struct {
	local  *runtime.Runtime
	remote *client.Client
	id     string
}

func (p *assistantEditor) run(a *app, success string, work func(context.Context, assistantStore) (func(), error)) {
	if a.editingAssistant.Peek() == p {
		p.perform(a, p.item, assistantAction{success: success}, work)
	}
}

type assistantOperation struct {
	problem, status *ui.Signal[string]
	busy            *ui.Signal[bool]
}

func newAssistantOperation() assistantOperation {
	return assistantOperation{status: ui.NewSignal(""), problem: ui.NewSignal(""), busy: ui.NewSignal(false)}
}

type assistantAction struct {
	success    string
	testServer bool
}

func (p assistantOperation) perform(a *app, item assistant, action assistantAction, work func(context.Context, assistantStore) (func(), error)) {
	if p.busy.Peek() {
		return
	}
	p.problem.Set("")
	p.status.Set("")
	store := assistantStore{id: item.ID}
	if item.Host == "" {
		store.local = a.back.runtime(a.back.home)
	} else if h := a.host(item.Host); h != nil && h.client != nil {
		store.remote = h.client
	} else {
		p.problem.Set(errNotConnected.Error())
		return
	}
	p.busy.Set(true)
	go func() {
		limit := callTimeout
		if action.testServer {
			limit += time.Minute
		}
		ctx, cancel := context.WithTimeout(a.ctx, limit)
		defer cancel()
		apply, err := work(ctx, store)
		a.ui.Post(func() {
			defer p.busy.Set(false)
			if err != nil {
				msg := "Could not load settings. "
				if action.testServer {
					msg = "Could not test this server. "
				} else if action.success != "" {
					msg = "Could not save. "
					if store.remote != nil && !refused(err) {
						msg = "Could not save or confirm the change. Reload before trying again. "
					}
				}
				p.problem.Set(msg + strings.TrimPrefix(hostProblem(err), "history: "))
				return
			}
			apply()
			p.status.Set(action.success)
		})
	}()
}

func managedView[T any](ctx context.Context, c *client.Client, req wire.ManageRequest) (T, error) {
	var v T
	raw, err := c.ManageAssistants(ctx, req)
	if err == nil {
		err = json.Unmarshal(raw, &v)
	}
	return v, err
}

func (s assistantStore) detail(ctx context.Context) (runtime.AssistantDetailView, error) {
	if s.local != nil {
		return s.local.ReadAssistantByID(ctx, s.id)
	}
	return managedView[runtime.AssistantDetailView](ctx, s.remote, wire.ManageRequest{Action: wire.ManageDetail, ID: s.id})
}

func (s assistantStore) profile(ctx context.Context, save *runtime.AssistantProfile) (runtime.AssistantProfileView, error) {
	if s.local != nil {
		if save != nil {
			if err := s.local.SetAssistantProfile(ctx, s.id, *save); err != nil {
				return runtime.AssistantProfileView{}, err
			}
		}
		return s.local.ReadAssistantProfile(ctx, s.id)
	}
	req := wire.ManageRequest{Action: wire.ManageProfile, ID: s.id}
	if save != nil {
		req.Action, req.Instructions, req.Skills, req.Revision = wire.ManageSetProfile, &save.Instructions, save.Skills, save.Revision
	}
	return managedView[runtime.AssistantProfileView](ctx, s.remote, req)
}

func (p *assistantEditor) load(a *app) {
	p.run(a, "", func(ctx context.Context, s assistantStore) (func(), error) {
		detail, err := s.detail(ctx)
		if err != nil {
			return nil, err
		}
		profile, profileErr := s.profile(ctx, nil)
		var projects runtime.ProjectsView
		if s.local != nil {
			projects, err = s.local.ReadProjects(ctx)
		} else {
			projects, err = managedView[runtime.ProjectsView](ctx, s.remote, wire.ManageRequest{Action: wire.ManageProjects})
		}
		ids := []string{}
		for _, project := range detail.Projects {
			ids = append(ids, project.ID)
		}
		look := detail.Assistant.Avatar
		d := &assistantDraft{
			profile: profile, instructions: ui.NewSignal(profile.Instructions), selected: ui.NewSignalFunc(slices.Clone(profile.Skills), slices.Equal),
			savedMemory: detail.Memory, memory: ui.NewSignal(detail.Memory.Text),
			avatar: look, shape: ui.NewSignal(look.Shape), material: ui.NewSignal(look.Material), color: ui.NewSignal(look.Color),
			projects: projects.Projects, assigned: ui.NewSignalFunc(ids, slices.Equal),
		}
		if profileErr != nil {
			d.profileProblem = hostProblem(profileErr)
		} else if profile.Revision == "" {
			d.profileProblem = "Update this runtime to edit the profile."
		}
		if err != nil {
			d.projectProblem = hostProblem(err)
		}
		return func() { p.draft.Set(d) }, nil
	})
}

func (p *assistantEditor) saveProfile(a *app, d *assistantDraft) {
	profile := runtime.AssistantProfile{Instructions: d.instructions.Peek(), Skills: d.selected.Peek(), Revision: d.profile.Revision}
	p.run(a, "Profile saved", func(ctx context.Context, s assistantStore) (func(), error) {
		saved, err := s.profile(ctx, &profile)
		if err == nil && (saved.Instructions != profile.Instructions || !slices.Equal(saved.Skills, profile.Skills)) {
			return nil, runtime.ErrAssistantProfileChanged
		}
		return func() { d.profile = saved }, err
	})
}

func (p *assistantEditor) saveMemory(a *app, d *assistantDraft) {
	text, revision := d.memory.Peek(), d.savedMemory.Revision
	p.run(a, "Memory saved", func(ctx context.Context, s assistantStore) (func(), error) {
		var err error
		if s.local != nil {
			err = s.local.SetAssistantMemory(ctx, s.id, text, revision)
		} else {
			_, err = s.remote.ManageAssistants(ctx, wire.ManageRequest{Action: wire.ManageSetMemory, ID: s.id, Memory: &text, Revision: revision})
		}
		if err != nil {
			return nil, err
		}
		current, err := s.detail(ctx)
		if err != nil {
			return nil, err
		}
		if current.Memory.Problem != "" || current.Memory.Text != text {
			return nil, runtime.ErrAssistantMemoryChanged
		}
		return func() { d.savedMemory = current.Memory }, nil
	})
}

func (p *assistantEditor) changeProject(a *app, d *assistantDraft, id string) {
	removing := slices.Contains(d.assigned.Peek(), id)
	p.run(a, "Projects updated", func(ctx context.Context, s assistantStore) (func(), error) {
		var err error
		switch {
		case s.remote != nil:
			action := wire.ManageAddProject
			if removing {
				action = wire.ManageRemoveProject
			}
			_, err = s.remote.ManageAssistants(ctx, wire.ManageRequest{Action: action, ID: s.id, ProjectID: id})
		case removing:
			_, err = s.local.RemoveProjectAgent(ctx, id, s.id)
		default:
			_, err = s.local.AddProjectAgent(ctx, id, s.id)
		}
		return func() { d.assigned.Set(toggled(d.assigned.Peek(), id)) }, err
	})
}

func (p *assistantEditor) saveAvatar(a *app, d *assistantDraft) {
	definition := fmt.Sprintf(`{"shape":%q,"material":%q,"color":%q}`, d.shape.Peek(), d.material.Peek(), strings.ToLower(d.color.Peek()))
	look, err := runtime.PreviewAvatarJSON(definition)
	if err != nil {
		p.problem.Set(err.Error())
		return
	}
	p.run(a, "Avatar saved", func(ctx context.Context, s assistantStore) (func(), error) {
		var err error
		if s.local != nil {
			err = s.local.SetAssistantAvatarJSON(ctx, s.id, definition)
		} else {
			_, err = s.remote.ManageAssistants(ctx, wire.ManageRequest{Action: wire.ManageAvatar, ID: s.id, Avatar: json.RawMessage(definition)})
		}
		return func() {
			d.avatar = look
			d.color.Set(look.Color)
			if c := a.helpers[p.item.key()]; c != nil {
				c.setAvatar(look)
				a.refreshChatAvatar(c)
			}
		}, err
	})
}
