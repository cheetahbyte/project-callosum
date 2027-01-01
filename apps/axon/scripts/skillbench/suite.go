package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/cheetahbyte/axon/internal/prompt"
)

type suite struct {
	Target    string `json:"target"`
	Candidate string `json:"candidate"`
	Cases     []task `json:"cases"`
}

type task struct {
	ID      string   `json:"id"`
	Prompt  string   `json:"prompt"`
	Trigger *bool    `json:"trigger"`
	Match   []string `json:"match"`
	Reject  []string `json:"reject"`
}

func parse(data []byte) (suite, error) {
	var s suite
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return s, err
	}
	if dec.Decode(new(any)) != io.EOF || s.Target == "" || len(s.Cases) == 0 {
		return s, fmt.Errorf("expected one suite with target and cases")
	}
	seen := map[string]bool{}
	for _, t := range s.Cases {
		if t.ID == "" || seen[t.ID] || strings.TrimSpace(t.Prompt) == "" || t.Trigger == nil || len(t.Match) == 0 {
			return s, fmt.Errorf("case %q needs a unique id, prompt, trigger and at least one match", t.ID)
		}
		seen[t.ID] = true
		for _, list := range [][]string{t.Match, t.Reject} {
			for _, pattern := range list {
				re, err := regexp.Compile(pattern)
				if err != nil {
					return s, fmt.Errorf("%s: %w", t.ID, err)
				}
				if re.MatchString("") {
					return s, fmt.Errorf("%s: pattern %q matches empty text", t.ID, pattern)
				}
			}
		}
	}
	return s, nil
}

func (t task) failures(answer string) []string {
	var failed []string
	for _, p := range t.Match {
		if !regexp.MustCompile(p).MatchString(answer) {
			failed = append(failed, "missing: "+p)
		}
	}
	for _, p := range t.Reject {
		if regexp.MustCompile(p).MatchString(answer) {
			failed = append(failed, "unexpected: "+p)
		}
	}
	return failed
}

type arm struct {
	name, system, targetPath string
	files                    map[string]string
}

// Snapshot the allowed files before any model calls. Never open model-supplied paths.
func prepare(data []byte, dir string, s suite) ([]arm, string, error) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	var others []prompt.Skill
	var target prompt.Skill
	files := map[string]string{}
	for _, sk := range prompt.LoadSkillDirs(dir) {
		if sk.Hidden {
			continue
		}
		raw, err := os.ReadFile(sk.Path)
		if err != nil {
			return nil, "", err
		}
		sk.Path = "/skills/" + filepath.Base(filepath.Dir(sk.Path)) + "/SKILL.md"
		files[sk.Path] = string(raw)
		if sk.Name == s.Target {
			target = sk
		} else {
			others = append(others, sk)
		}
	}
	if target.Name == "" {
		return nil, "", fmt.Errorf("%q not indexed in %s", s.Target, dir)
	}
	without := map[string]string{}
	for path, text := range files {
		if path != target.Path {
			without[path] = text
		}
	}
	build := func(skills []prompt.Skill) string { return prompt.Build(prompt.Sources{}, skills) }
	arms := []arm{{"without", build(others), target.Path, without}}
	// Keep the target's position stable when changing its description.
	indexed := append([]prompt.Skill{}, others...)
	indexed = append(indexed, target)
	slices.SortFunc(indexed, func(a, b prompt.Skill) int { return strings.Compare(a.Name, b.Name) })
	arms = append(arms, arm{"current", build(indexed), target.Path, files})
	if strings.TrimSpace(s.Candidate) != "" {
		for i := range indexed {
			if indexed[i].Name == s.Target {
				indexed[i].PromptDescription = s.Candidate
			}
		}
		candidate := build(indexed)
		if candidate == arms[1].system {
			return nil, "", fmt.Errorf("candidate does not change the index")
		}
		arms = append(arms, arm{"candidate", candidate, target.Path, files})
	}
	h := sha256.New()
	h.Write(data)
	if err := json.NewEncoder(h).Encode(files); err != nil {
		return nil, "", err
	}
	for _, a := range arms {
		_, _ = io.WriteString(h, a.system)
	}
	return arms, fmt.Sprintf("%x", h.Sum(nil)), nil
}
