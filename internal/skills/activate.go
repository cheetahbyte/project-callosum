package skills

import (
	"errors"
	"fmt"
	"slices"

	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// MaxActive is the most skills one run may activate.
const MaxActive = 4

// ErrSelection is wrapped by CheckNames for a selection no run accepts.
var ErrSelection = errors.New("invalid skill selection")

// CheckNames enforces the selection policy for one run: at most MaxActive
// distinct valid names. It reads nothing.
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

// ActivationError says why a named skill cannot be activated. Nothing
// should be sent: a skill the user named that cannot be sent would silently
// change the task.
type ActivationError struct {
	Name string
	// Skill is the skill that was found but is unusable (Unusable set), or
	// the zero Skill when no searched root has the name.
	Skill    Skill
	userOnly bool
}

// NotFound reports whether no searched root has the skill.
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

// Activate checks names with CheckNames and loads each skill, in order,
// with the precedence of Load. Every returned skill is usable and carries
// its Body. It fails on the first unknown or unusable skill with an
// *ActivationError, and returns no partial selection. Activation reads
// files only: it runs nothing and grants nothing.
func Activate(r Roots, names []string) ([]Skill, error) {
	return activate(r, names, SourceUser, SourceProject)
}

// ActivateUser is Activate for a saved assistant profile. It searches only
// the user root, irrespective of the presence of a workspace copy.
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

// ForRun is the run input of activated skills, in order, for
// inference.Durable.Skills or inference.Tools.Skills, which label them as
// untrusted instructions in the system prompt.
func ForRun(active []Skill) []inference.Skill {
	out := make([]inference.Skill, len(active))
	for i, s := range active {
		out[i] = inference.Skill{Name: s.Name, Source: s.Source, Text: s.Body}
	}
	return out
}
