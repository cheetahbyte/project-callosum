// Package skills finds Agent Skills (NAME/SKILL.md) in a workspace's
// .agents/skills directory and the user's ~/.agents/skills directory, and
// loads one by name with bounded, contained reads.
//
// A skill is untrusted instructions. Nothing here runs a skill's files or
// reads anything in its directory other than SKILL.md.
//
//	list, err := skills.List(skills.Roots{Workspace: cwd, Home: home})
//	s, err := skills.Load(roots, "review") // errors.Is(err, skills.ErrNotFound)
//	if s.Unusable != "" { ... }
package skills

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

// Sources of a skill. The user root wins a collision.
const (
	SourceUser    = "user"
	SourceProject = "project"
)

// Dir is the skills directory under both the workspace and the home directory.
const Dir = ".agents/skills"

// File is the only file of a skill that is read.
const File = "SKILL.md"

// Reasons a skill cannot be used, besides those of localtools (absent,
// empty, too_large, not_text, not_regular, outside, unreadable).
const (
	UnusableNoFrontmatter = "no_frontmatter"
	UnusableNameMismatch  = "name_mismatch"
	UnusableNoDescription = "no_description"
	UnusableBadName       = "bad_name"
)

// ErrNotFound is returned by Load when neither root has the skill.
var ErrNotFound = errors.New("skill not found")

// Roots are the directories skills are found in.
type Roots struct {
	// Workspace is the workspace directory; skills are read from its
	// .agents/skills and may not resolve outside it.
	Workspace string
	// Home is the user's home directory, or "" when there is none; skills
	// are read from its .agents/skills, following symlinks.
	Home string
}

// Skill is one skill directory.
type Skill struct {
	Name   string // the directory name
	Source string // SourceUser or SourceProject
	Path   string // display path: .agents/skills/NAME/SKILL.md or ~/.agents/skills/NAME/SKILL.md
	// Description is the frontmatter description of a usable skill.
	Description string
	// Body is the instructions after the frontmatter, trimmed; set by Load
	// only. It is untrusted content and is never shown.
	Body string
	// Size and SHA256 describe the whole file; they are safe to show.
	Size   int64
	SHA256 string
	// Unusable is the reason the skill cannot be used, or "".
	Unusable string
	// ShadowedBy is SourceUser for a project skill the user root overrides.
	ShadowedBy string
}

var validName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidName reports whether name can name a skill: 1 to 64 lowercase ASCII
// letters, digits and single inner hyphens.
func ValidName(name string) bool { return len(name) <= 64 && validName.MatchString(name) }

// Load finds the skill name, first in the user root and then in the
// project root, and reads it. The user root wins even when its skill is
// unusable, so that a workspace never substitutes its own copy. It returns
// ErrNotFound when neither root has a directory of that name.
func Load(r Roots, name string) (Skill, error) {
	if !ValidName(name) {
		return Skill{}, ErrNotFound
	}
	return load(r, name, SourceUser, SourceProject)
}

func load(r Roots, name string, sources ...string) (Skill, error) {
	for _, src := range sources {
		s := read(r, src, name, true)
		if s.Unusable != localtoolsAbsent {
			return s, nil
		}
	}
	return Skill{}, ErrNotFound
}

// Problem is a root that could not be listed.
type Problem struct {
	Source, Reason string
}

// List returns every skill directory of both roots, sorted by name with
// the user's first on a tie, marking shadowed project skills, and the
// roots that could not be listed. A missing root is not a problem.
func List(r Roots) ([]Skill, []Problem) {
	var out []Skill
	var problems []Problem
	seen := map[string]bool{}
	for _, src := range []string{SourceUser, SourceProject} {
		names, reason := entries(r, src)
		if reason != "" {
			problems = append(problems, Problem{Source: src, Reason: reason})
		}
		for _, name := range names {
			var s Skill
			if ValidName(name) {
				s = read(r, src, name, false)
				if s.Unusable == localtoolsAbsent {
					continue // a directory without SKILL.md is not a skill
				}
			} else {
				s = Skill{Name: name, Source: src, Path: displayPath(src, name), Unusable: UnusableBadName}
			}
			if src == SourceProject && seen[name] {
				s.ShadowedBy = SourceUser
			}
			seen[name] = true
			out = append(out, s)
		}
	}
	slices.SortStableFunc(out, func(a, b Skill) int { return strings.Compare(a.Name, b.Name) })
	return out, problems
}

const localtoolsAbsent = localtools.SkipAbsent

// entries lists the directory names in the root of src, skipping dot
// entries and plain files. A missing root lists nothing.
func entries(r Roots, src string) ([]string, string) {
	var list []fs.DirEntry
	var stat func(name string) (fs.FileInfo, error)
	switch src {
	case SourceUser:
		if r.Home == "" {
			return nil, ""
		}
		dir := filepath.Join(r.Home, filepath.FromSlash(Dir))
		var err error
		if list, err = os.ReadDir(dir); err != nil {
			if reason := dirReason(err); reason == "" {
				return nil, ""
			}
			return nil, localtools.SkipUnreadable // symlinks are followed here: nothing escapes
		}
		stat = func(name string) (fs.FileInfo, error) { return os.Stat(filepath.Join(dir, name)) }
	default:
		root, err := os.OpenRoot(r.Workspace)
		if err != nil {
			return nil, dirReason(err)
		}
		defer func() { _ = root.Close() }() // read-only
		f, err := root.Open(filepath.FromSlash(Dir))
		if err != nil {
			return nil, dirReason(err)
		}
		list, err = f.ReadDir(-1)
		_ = f.Close() // read-only
		if err != nil {
			return nil, localtools.SkipUnreadable
		}
		stat = func(name string) (fs.FileInfo, error) { return root.Stat(filepath.Join(filepath.FromSlash(Dir), name)) }
	}
	var names []string
	for _, e := range list {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if e.Type()&fs.ModeSymlink != 0 {
			// Keep a symlink that escapes or dangles: read reports why.
			if fi, err := stat(name); err == nil && !fi.IsDir() {
				continue
			}
		} else if !e.IsDir() {
			continue
		}
		names = append(names, name)
	}
	return names, ""
}

// dirReason is the reason a root directory cannot be listed, or "" when it
// is missing. Like localtools, an os.Root error that is neither is an escape.
func dirReason(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return ""
	case errors.Is(err, fs.ErrPermission):
		return localtools.SkipUnreadable
	}
	return localtools.SkipOutside
}

// read reads the skill name of src. body keeps the instructions.
func read(r Roots, src, name string, body bool) Skill {
	s := Skill{Name: name, Source: src, Path: displayPath(src, name)}
	var text localtools.Guidance
	switch src {
	case SourceUser:
		text = readUser(r.Home, name)
	default:
		text = readProject(r.Workspace, name)
	}
	if !text.Loaded() {
		s.Unusable = text.Skipped
		return s
	}
	s.Size, s.SHA256 = text.Size, text.SHA256
	fields, rest, ok := frontmatter(text.Text)
	switch {
	case !ok:
		s.Unusable = UnusableNoFrontmatter
	case fields["name"] != name:
		s.Unusable = UnusableNameMismatch
	case fields["description"] == "":
		s.Unusable = UnusableNoDescription
	case strings.TrimSpace(rest) == "":
		s.Unusable = localtools.SkipEmpty
	default:
		s.Description = fields["description"]
		if body {
			s.Body = strings.TrimSpace(rest)
		}
	}
	return s
}

func displayPath(src, name string) string {
	p := Dir + "/" + name + "/" + File
	if src == SourceUser {
		return "~/" + p
	}
	return p
}

// readProject reads through the workspace root: symlinks are followed
// only while they stay inside it.
func readProject(workspace, name string) localtools.Guidance {
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return localtools.Guidance{Skipped: localtools.SkipUnreadable}
	}
	defer func() { _ = root.Close() }() // read-only
	return localtools.ReadText(root, filepath.Join(filepath.FromSlash(Dir), name, File))
}

// readUser resolves symlinks under the user root wherever they point, then
// reads the file with the same checks.
func readUser(home, name string) localtools.Guidance {
	if home == "" {
		return localtools.Guidance{Skipped: localtools.SkipAbsent}
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(home, filepath.FromSlash(Dir), name, File))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return localtools.Guidance{Skipped: localtools.SkipAbsent}
	case err != nil:
		return localtools.Guidance{Skipped: localtools.SkipUnreadable}
	}
	root, err := os.OpenRoot(filepath.Dir(resolved))
	if err != nil {
		return localtools.Guidance{Skipped: localtools.SkipUnreadable}
	}
	defer func() { _ = root.Close() }() // read-only
	return localtools.ReadText(root, filepath.Base(resolved))
}

// frontmatter splits a leading "---" block of "key: value" lines from the
// body. Values may be quoted or a folded (>) or literal (|) block. ok is
// false without a closed block.
func frontmatter(src string) (fields map[string]string, body string, ok bool) {
	src = strings.TrimPrefix(src, "\xef\xbb\xbf")
	src = strings.ReplaceAll(src, "\r\n", "\n")
	rest, found := strings.CutPrefix(src, "---\n")
	if !found {
		return nil, src, false
	}
	var block []string
	for {
		line, after, more := strings.Cut(rest, "\n")
		if strings.TrimRight(line, " \t") == "---" {
			body = after
			break
		}
		if !more {
			return nil, src, false
		}
		block = append(block, line)
		rest = after
	}
	fields = map[string]string{}
	for i := 0; i < len(block); i++ {
		line := block[i]
		if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '#' {
			continue
		}
		key, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		value = strings.TrimSpace(value)
		if style := strings.TrimRight(value, "+-"); style == ">" || style == "|" {
			var parts []string
			for i+1 < len(block) && (block[i+1] == "" || block[i+1][0] == ' ' || block[i+1][0] == '\t') {
				i++
				parts = append(parts, strings.TrimSpace(block[i]))
			}
			sep := " "
			if style == "|" {
				sep = "\n"
			}
			value = strings.TrimSpace(strings.Join(parts, sep))
		} else {
			value = unquote(value)
		}
		fields[strings.TrimSpace(key)] = value
	}
	return fields, body, true
}

func unquote(v string) string {
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		return strings.TrimSpace(v[1 : len(v)-1])
	}
	return v
}
