package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/skills"
)

const MaxSkills = skills.MaxActive

type Skill = skills.Skill

type SkillProblem = skills.Problem

type ActiveSkill struct {
	Name, Source, Path string
	Bytes              int64
	SHA256             string
}

func ValidSkillName(name string) bool { return skills.ValidName(name) }

func (rt *Runtime) Skills() ([]Skill, []SkillProblem) {
	return skills.List(rt.skillRoots(false))
}

type SkillsView struct {
	Version int         `json:"version"`
	Skills  []SkillItem `json:"skills"`
}

type SkillItem struct {
	Name        string `json:"name"`
	Source      string `json:"source"`
	Description string `json:"description"`
}

func (rt *Runtime) ReadSkills(userOnly bool) SkillsView {
	return SkillsView{Version: ReadVersion, Skills: usableSkills(rt.skillRoots(userOnly))}
}

func usableSkills(roots skills.Roots) []SkillItem {
	listed, _ := skills.List(roots)
	items := []SkillItem{}
	for _, s := range listed {
		if s.Unusable == "" && s.ShadowedBy == "" {
			items = append(items, SkillItem{Name: s.Name, Source: s.Source, Description: s.Description})
		}
	}
	return items
}

func (rt *Runtime) skillRoots(userOnly bool) skills.Roots {
	roots := skills.Roots{Home: rt.opt.UserHome}
	if !userOnly {
		roots.Workspace, _ = rt.canonicalWorkspace()
	}
	return roots
}

func checkSkillNames(names []string) error {
	if err := skills.CheckNames(names); err != nil {
		return &inference.InputError{Field: "skills", Message: err.Error()}
	}
	return nil
}

func (rt *Runtime) activate(names []string, userOnly bool, emit func(Event)) ([]inference.Skill, error) {
	if len(names) == 0 {
		return nil, nil
	}
	if userOnly {
		active, err := skills.ActivateUser(rt.opt.UserHome, names)
		return reportSkills(active, err, emit)
	}
	active, err := skills.Activate(rt.skillRoots(false), names)
	return reportSkills(active, err, emit)
}

func (rt *Runtime) activateAssistantProfile(ctx context.Context, id string) (inference.AssistantContext, error) {
	p, err := rt.AssistantProfile(ctx, id)
	if err != nil {
		return inference.AssistantContext{}, err
	}
	instructions := p.Instructions
	if p.Description != "" {
		instructions = "Description: " + p.Description + "\n\n" + instructions
	}
	if strings.TrimSpace(instructions) == "" {
		instructions = ""
	}
	return inference.AssistantContext{Instructions: instructions}, nil
}

func reportSkills(active []skills.Skill, err error, emit func(Event)) ([]inference.Skill, error) {
	if refused, ok := errors.AsType[*skills.ActivationError](err); ok {
		return nil, &RefusalError{Reason: RefusedSkill, Skill: refused.Name, Detail: refused.Error(), Err: err}
	}
	if err != nil {
		return nil, &inference.InputError{Field: "skills", Message: err.Error()}
	}
	for _, s := range active {
		emit(Event{Kind: EventSkill, Skill: &ActiveSkill{Name: s.Name, Source: s.Source, Path: s.Path, Bytes: s.Size, SHA256: s.SHA256}})
	}
	return skills.ForRun(active), nil
}

func skillBytes(active []inference.Skill) int {
	n := 0
	for _, s := range active {
		n += len(s.Text)
	}
	return n
}

func (rt *Runtime) skillLibrary(d admission, emit func(Event)) *inference.SkillLibrary {
	assistant := d.assistantProfileID != "" || d.assistantChatID != "" || d.projectAssignmentWorkID != "" ||
		d.projectTurnWorkID != "" || d.assistantTriggerID != ""
	if !assistant {
		return nil
	}
	roots := rt.skillRoots(d.assistantChatID != "")
	library := &inference.SkillLibrary{}
	for _, s := range usableSkills(roots) {
		library.Entries = append(library.Entries, inference.SkillEntry(s))
	}
	library.Load = func(name string) (string, error) {
		s, err := skills.Load(roots, name)
		if err != nil {
			return "", fmt.Errorf("no skill named %q is available", name)
		}
		if s.Unusable != "" {
			return "", fmt.Errorf("skill %q cannot be used (%s)", name, s.Unusable)
		}
		emit(Event{Kind: EventSkill, Skill: &ActiveSkill{Name: s.Name, Source: s.Source, Path: s.Path, Bytes: s.Size, SHA256: s.SHA256}})
		return s.Body, nil
	}
	return library
}
