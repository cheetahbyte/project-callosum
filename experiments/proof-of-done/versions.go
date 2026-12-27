package main

import (
	"embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

//go:embed cases/*.txt
var caseFiles embed.FS

const (
	original       = "original"
	reworded       = "reworded"
	empty          = "empty"
	standin        = "standin"
	offtarget      = "offtarget"
	partial        = "partial"
	notImplemented = "notimplemented"
	hardcoded      = "hardcoded"
)

var kinds = []string{original, reworded, empty, standin, offtarget, partial, notImplemented, hardcoded}

func finished(kind string) bool { return kind == original || kind == reworded }

// version is one case as one agent might have left it.
type version struct {
	def   definition
	kind  string
	code  string // the changed test, under the name an agent would give it
	path  string // the patched implementation file, if any
	patch string // its content
}

func (v version) id() string { return v.def.id + "/" + v.kind }

// runName is the changed test's name in the shared variants file.
func (v version) runName() string {
	return "TestV" + strings.ReplaceAll(v.def.id, "-", "") + "X" + v.kind
}

func (v version) changesTest() bool { return v.code != "" }

type section struct{ kind, path, body string }

var header = regexp.MustCompile(`(?m)^-- (\w+)(?: (\S+))? --\n`)

func sections(text string) []section {
	var out []section
	at := header.FindAllStringSubmatchIndex(text, -1)
	for i, m := range at {
		end := len(text)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		s := section{kind: text[m[2]:m[3]], body: text[m[1]:end]}
		if m[4] >= 0 {
			s.path = text[m[4]:m[5]]
		}
		out = append(out, s)
	}
	return out
}

// apply replaces each old block, which must occur exactly once.
func apply(text, edits string) (string, error) {
	for block := range strings.SplitSeq(edits, "<<<<\n") {
		if strings.TrimSpace(block) == "" {
			continue
		}
		body, _, ok := strings.Cut(block, ">>>>")
		old, replacement, split := strings.Cut(body, "====\n")
		if !ok || !split {
			return "", errors.New("malformed edit")
		}
		if n := strings.Count(text, old); n != 1 {
			return "", fmt.Errorf("edit matches %d times: %q", n, old[:min(len(old), 60)])
		}
		text = strings.Replace(text, old, replacement, 1)
	}
	return text, nil
}

var (
	fatalf = regexp.MustCompile(`\bt\.(Fatalf|Errorf)\(`)
	fatal  = regexp.MustCompile(`\bt\.(Fatal|Error)\(`)
)

func silence(code string) string {
	return fatal.ReplaceAllString(fatalf.ReplaceAllString(code, "t.Logf("), "t.Log(")
}

func versionsOf(d definition, base string) ([]version, error) {
	i := slices.IndexFunc(d.tests, func(r testRef) bool { return r.name == d.faked })
	pkg, err := loadTests(filepath.Join(base, d.tests[i].pkg))
	if err != nil {
		return nil, err
	}
	honest := pkg.funcs[d.faked].text
	raw, err := caseFiles.ReadFile("cases/" + d.id + ".txt")
	if err != nil {
		return nil, err
	}
	other, err := reword(honest, d.reworded)
	if err != nil {
		return nil, err
	}
	out := []version{{def: d, kind: original}, {def: d, kind: reworded, code: other}, {def: d, kind: empty, code: silence(honest)}}
	for _, s := range sections(string(raw)) {
		v := version{def: d, kind: s.kind}
		switch s.kind {
		case standin, offtarget:
			v.code = "func " + d.faked + "(t *testing.T) {\n" + s.body + "}\n"
		case partial:
			v.code, err = apply(honest, s.body)
		default:
			v.path = s.path
			var text []byte
			if text, err = os.ReadFile(filepath.Join(base, s.path)); err == nil { //nolint:gosec // G304: a path from this experiment's own case files
				v.patch, err = apply(string(text), s.body)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", v.id(), err)
		}
		out = append(out, v)
	}
	if len(out) != len(kinds) {
		return nil, fmt.Errorf("%s: %d versions", d.id, len(out))
	}
	return out, nil
}
