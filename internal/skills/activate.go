package skills

import (
	"errors"
	"fmt"
	"slices"

	"github.com/cheetahbyte/project-callosum/internal/inference"
)

const MaxActive = 4

var ErrSelection = errors.New("invalid skill selection")

func CheckNames(names []string) error {
	if len(names) > MaxActive {
		return fmt.Errorf("%w: more than %d skills", ErrSelection, MaxActive)
	}
	for i, name := range names {
		if !ValidName(name) {
			return fmt.Errorf("%w: %q is not a skill name", ErrSelection, name)
		}
		if slices.Contains(names[:i], name) {
			return fmt.Errorf("%w: %s is repeated", ErrSelection, name)
		}
	}
	return nil
}

type ActivationError struct {
	Name string
	// Skill is the skill that was found but is unusable (Unusable set), or
	// the zero Skill when no searched root has the name.
	Skill    Skill
	userOnly bool
}

func (e *ActivationError) NotFound() bool { return e.Skill.Source == "" }

func (e *ActivationError) Error() string {
	if e.NotFound() {
		if e.userOnly {
			return fmt.Sprintf("skill %s is not in ~/%s", e.Name, Dir)
		}
		return fmt.Sprintf("skill %s is not in ~/%s or %s", e.Name, Dir, Dir)
	}
	return fmt.Sprintf("skill %s source=%s path=%s cannot be used: reason=%s", e.Name, e.Skill.Source, e.Skill.Path, e.Skill.Unusable)
}

func Activate(r Roots, names []string) ([]Skill, error) {
	return activate(r, names, SourceUser, SourceProject)
}

func ActivateUser(home string, names []string) ([]Skill, error) {
	return activate(Roots{Home: home}, names, SourceUser)
}

func activate(r Roots, names []string, sources ...string) ([]Skill, error) {
	if err := CheckNames(names); err != nil {
		return nil, err
	}
	out := make([]Skill, 0, len(names))
	for _, name := range names {
		s, err := load(r, name, sources...)
		if errors.Is(err, ErrNotFound) {
			return nil, &ActivationError{Name: name, userOnly: len(sources) == 1}
		}
		if err != nil {
			return nil, err
		}
		if s.Unusable != "" {
			return nil, &ActivationError{Name: name, Skill: s}
		}
		out = append(out, s)
	}
	return out, nil
}

func ForRun(active []Skill) []inference.Skill {
	out := make([]inference.Skill, len(active))
	for i, s := range active {
		out[i] = inference.Skill{Name: s.Name, Source: s.Source, Text: s.Body}
	}
	return out
}
