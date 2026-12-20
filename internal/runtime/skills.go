package runtime

import (
	"errors"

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
	return skills.List(rt.skillRoots())
}

func (rt *Runtime) skillRoots() skills.Roots {
	workspace, _ := rt.canonicalWorkspace()
	return skills.Roots{Workspace: workspace, Home: rt.opt.UserHome}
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
func (rt *Runtime) activate(names []string, emit func(Event)) ([]inference.Skill, error) {
	if len(names) == 0 {
		return nil, nil
	}
	active, err := skills.Activate(rt.skillRoots(), names)
	if refused, ok := errors.AsType[*skills.ActivationError](err); ok {
		return nil, &RefusalError{Reason: RefusedSkill, Skill: refused.Name, Detail: refused.Error(), Err: err}
	}
	if err != nil {
		return nil, checkSkillNames(names)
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
