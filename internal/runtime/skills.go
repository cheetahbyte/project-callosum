package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/skills"
)

// MaxSkills is the most skills one run may activate.
const MaxSkills = skills.MaxActive

// Skill is a skill directory found in the workspace's .agents/skills
// ("project") or the user's ("user"). The user's wins a name collision; the
// project's copy is then ShadowedBy "user". Unusable says why a skill
// cannot be activated. A listing never holds a skill's instructions.
type Skill = skills.Skill

// SkillProblem is a skills directory that could not be listed.
type SkillProblem = skills.Problem

// ActiveSkill describes a skill activated for a run, without its text.
type ActiveSkill struct {
	Name, Source, Path string
	Bytes              int64
	SHA256             string
}

// ValidSkillName reports whether name can name a skill.
func ValidSkillName(name string) bool { return skills.ValidName(name) }

// Skills lists the skills of the workspace and the user, sorted by name,
// and the directories that could not be listed. It reads files only:
// nothing is contacted, run or recorded.
func (rt *Runtime) Skills() ([]Skill, []SkillProblem) {
	return skills.List(rt.skillRoots(false))
}

// SkillsView lists the usable skill choices without paths or instructions.
type SkillsView struct {
	Version int         `json:"version"`
	Skills  []SkillItem `json:"skills"`
}

// SkillItem is a usable, unshadowed skill in the requested scope.
type SkillItem struct {
	Name        string `json:"name"`
	Source      string `json:"source"`
	Description string `json:"description"`
}

// ReadSkills lists selectable skills offline. User-only listings do not
// read the workspace at all.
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

// checkSkillNames refuses a selection no run accepts, reading nothing.
func checkSkillNames(names []string) error {
	if err := skills.CheckNames(names); err != nil {
		return &inference.InputError{Field: "skills", Message: err.Error()}
	}
	return nil
}

// activate loads the skills an agent run names, in order, and emits each
// one without its text. The whole selection is refused when one skill is
// unknown or unusable: sending the rest would silently change the task.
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

// activateAssistantProfile resolves the current profile once per interactive
// turn. A profile skill never reads from a project, even when chat has tools.
func (rt *Runtime) activateAssistantProfile(ctx context.Context, id string, emit func(Event)) (inference.AssistantContext, error) {
	p, err := rt.AssistantProfile(ctx, id)
	if err != nil {
		return inference.AssistantContext{}, err
	}
	active, err := skills.ActivateUser(rt.opt.UserHome, p.Skills)
	loaded, err := reportSkills(active, err, emit)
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
	return inference.AssistantContext{Instructions: instructions, Skills: loaded}, nil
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

// skillBytes is the size of the skill text a run sends.
func skillBytes(active []inference.Skill) int {
	n := 0
	for _, s := range active {
		n += len(s.Text)
	}
	return n
}

// skillLibrary offers every usable skill to an assistant's run on demand
// (spec 0059). Its main chat sees user skills only; work in a project also
// sees the project's. Nothing is read until the model loads a skill.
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
