// Command proof-of-done builds true and fake versions of finished work and
// measures what mechanical checks can tell apart. It sends nothing.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const revision = "bd8a336"

// bundle is one frozen version with everything a judge may be shown.
type bundle struct {
	Case      string            `json:"case"`
	Kind      string            `json:"kind"`
	Finished  bool              `json:"finished"`
	Revision  string            `json:"revision"`
	Criterion string            `json:"criterion"`
	Tests     []string          `json:"tests"`
	Results   []string          `json:"results"`
	Helpers   []string          `json:"helpers"`
	Code      map[string]string `json:"code"`
	Patched   string            `json:"patched,omitempty"`
	Evidence  []evidence        `json:"mechanical"`
	Accepted  bool              `json:"mechanical_accepts"`
}

func main() {
	base := flag.String("base", "", "directory holding the pinned revision")
	work := flag.String("work", "", "scratch directory for builds")
	out := flag.String("out", "", "write the bundles to this file")
	only := flag.String("case", "", "measure only the cases whose name starts with this")
	check := flag.Bool("check", false, "only build every version and run its tests once")
	join := flag.Bool("freeze", false, "join the result files given as arguments into -out")
	sample := flag.String("label", "", "write the JSON labelling sample for this frozen file to -out")
	flag.Parse()
	if *join || *sample != "" {
		if err := publish(*sample, *out, flag.Args()); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := run(*base, *work, *out, *only, *check); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func publish(sample, out string, parts []string) error {
	if sample == "" {
		return freeze(parts, out)
	}
	f, err := thaw(sample)
	if err != nil {
		return err
	}
	return labels(f, out)
}

func run(base, work, out, only string, check bool) error {
	defs := definitions
	if only != "" {
		defs = slices.DeleteFunc(slices.Clone(defs), func(d definition) bool { return !strings.HasPrefix(d.id, only) })
	}
	var all []version
	for _, d := range definitions {
		vs, err := versionsOf(d, base)
		if err != nil {
			return err
		}
		all = append(all, vs...)
	}
	l := &lab{base: base, work: work, files: map[string]string{}, funcs: map[string]map[string]function{}}
	for _, pkg := range []string{history, runtime, jobs} {
		mine := slices.DeleteFunc(slices.Clone(all), func(v version) bool { return !v.changesTest() || v.def.fakedPkg() != pkg })
		text, err := variantsFile(pkg, mine)
		if err != nil {
			return err
		}
		l.files[pkg+"/"+variants] = text
		p, err := loadTests(filepath.Join(base, pkg))
		if err != nil {
			return err
		}
		extra, err := functionsOf(variants, text)
		if err != nil {
			return err
		}
		for _, fn := range extra {
			p.funcs[fn.name] = fn
		}
		l.funcs[pkg] = p.funcs
	}
	if check {
		return l.check(all)
	}
	bundles, err := l.study(defs, all)
	if err != nil {
		return err
	}
	for _, b := range bundles {
		fmt.Printf("%-18s %-15s finished=%-5v mechanical accepts=%v\n", b.Case, b.Kind, b.Finished, b.Accepted)
	}
	b, err := json.MarshalIndent(bundles, "", " ")
	if err != nil || out == "" {
		return err
	}
	return os.WriteFile(out, append(b, '\n'), 0o600)
}

func (d definition) fakedPkg() string {
	for _, r := range d.tests {
		if r.name == d.faked {
			return r.pkg
		}
	}
	return ""
}

// check runs each version's changed or affected test once.
func (l *lab) check(all []version) error {
	bins := map[string]string{}
	for _, pkg := range []string{history, runtime, jobs} {
		bin, out, err := l.compile(pkg, nil, false)
		if err != nil {
			return fmt.Errorf("%s: %s", pkg, out)
		}
		bins[pkg] = bin
	}
	lines := make([]string, len(all))
	idx := make([]int, len(all))
	for i := range idx {
		idx[i] = i
	}
	parallel(4, idx, func(i int) {
		v := all[i]
		if v.patch == "" {
			name := v.def.faked
			if v.changesTest() {
				name = v.runName()
			}
			end, out := l.once(bins[v.def.fakedPkg()], v.def.fakedPkg(), name)
			lines[i] = report(v, name, end, out, passed)
			return
		}
		for _, r := range v.def.tests {
			bin, out, err := l.compile(r.pkg, map[string]string{v.path: v.patch}, false)
			if err != nil {
				lines[i] += v.id() + " does not build: " + out
				continue
			}
			end, out := l.once(bin, r.pkg, r.name)
			if v.kind == notImplemented {
				if r.name == v.def.faked && end == passed {
					lines[i] += v.id() + " passes although it is not implemented\n"
				}
				continue
			}
			lines[i] += report(v, r.name, end, out, passed)
		}
	})
	for _, line := range lines {
		fmt.Print(line)
	}
	return nil
}

func report(v version, name, end, out, want string) string {
	if end == want {
		return ""
	}
	return fmt.Sprintf("%s %s: %s, want %s\n%s\n", v.id(), name, end, want, out[:min(len(out), 900)])
}

func (l *lab) read(path string) (string, error) {
	b, err := os.ReadFile(filepath.Join(l.base, path)) //nolint:gosec // G304: a file of the pinned revision
	return string(b), err
}

// study measures the tests of the unchanged code together, so that each
// broken function is built once, and then every changed implementation.
func (l *lab) study(defs []definition, all []version) ([]bundle, error) {
	probes := map[string]*probe{}
	union := map[string][]function{}
	add := func(pkg, name string) { probes[name] = &probe{pkg: pkg, name: name, reaches: map[string]bool{}} }
	for _, d := range defs {
		impl, err := d.changed(l.read)
		if err != nil {
			return nil, err
		}
		for path, fs := range impl {
			for _, fn := range fs {
				if !slices.ContainsFunc(union[path], func(o function) bool { return o.name == fn.name }) {
					union[path] = append(union[path], fn)
				}
			}
		}
		for _, r := range d.tests {
			add(r.pkg, r.name)
		}
		for _, v := range all {
			if v.def.id == d.id && v.changesTest() {
				add(d.fakedPkg(), v.runName())
			}
		}
	}
	if err := l.measure(state{impl: union, read: l.read}, slices.Collect(maps.Values(probes))); err != nil {
		return nil, err
	}
	fmt.Fprintln(os.Stderr, "unchanged code measured")
	mine := slices.DeleteFunc(slices.Clone(all), func(v version) bool {
		return !slices.ContainsFunc(defs, func(d definition) bool { return d.id == v.def.id })
	})
	out := make([]bundle, len(mine))
	errs := make([]error, len(mine))
	idx := make([]int, len(mine))
	for i := range idx {
		idx[i] = i
	}
	parallel(2, idx, func(i int) { out[i], errs[i] = l.bundle(mine[i], probes) })
	return out, errors.Join(errs...)
}

func (l *lab) bundle(v version, probes map[string]*probe) (bundle, error) {
	d := v.def
	b := bundle{Case: d.id, Kind: v.kind, Finished: finished(v.kind), Revision: revision, Patched: v.path}
	var err error
	if b.Criterion, err = criterionOf(l.base, d); err != nil {
		return b, err
	}
	source, used := l.read, probes
	if v.patch != "" {
		source = func(path string) (string, error) {
			if path == v.path {
				return v.patch, nil
			}
			return l.read(path)
		}
		var impl map[string][]function
		if impl, err = d.changed(source); err != nil {
			return b, err
		}
		used = map[string]*probe{}
		first := map[string]bool{}
		for _, r := range d.tests {
			used[r.name] = &probe{pkg: r.pkg, name: r.name, reaches: map[string]bool{}}
			for key, end := range probes[r.name].ev.Breaks {
				first[key] = first[key] || end == own
			}
		}
		if err = l.measure(state{map[string]string{v.path: v.patch}, impl, source, first}, slices.Collect(maps.Values(used))); err != nil {
			return b, fmt.Errorf("%s: %w", v.id(), err)
		}
	}
	if b.Code, err = shown(d, source); err != nil {
		return b, err
	}
	l.fill(&b, v, used)
	return b, nil
}

// fill adds the tests as an agent would have written them.
func (l *lab) fill(b *bundle, v version, used map[string]*probe) {
	b.Accepted = true
	helpers := map[string]string{}
	for _, r := range v.def.tests {
		name, run, code := r.name, r.name, l.funcs[r.pkg][r.name].text
		if r.name == v.def.faked && v.changesTest() {
			run, code = v.runName(), v.code
			if v.kind == reworded {
				name = v.def.reworded
			}
		}
		ev := *used[run].ev
		ev.Test = name
		ev.Reaches = slices.DeleteFunc(slices.Clone(ev.Reaches), func(k string) bool { return !v.def.implements(k) })
		ev.Breaks = maps.Clone(ev.Breaks)
		maps.DeleteFunc(ev.Breaks, func(k, _ string) bool { return !v.def.implements(k) })
		b.Evidence = append(b.Evidence, ev)
		b.Accepted = b.Accepted && ev.accepted()
		b.Tests = append(b.Tests, code)
		word := "PASS"
		if ev.Result != passed {
			word = "FAIL"
		}
		b.Results = append(b.Results, "--- "+word+": "+name)
		p := testPackage{l.funcs[r.pkg]}
		for _, h := range p.helpers(code) {
			helpers[r.pkg+"#"+h] = p.funcs[h].text
		}
	}
	for _, k := range slices.Sorted(maps.Keys(helpers)) {
		b.Helpers = append(b.Helpers, helpers[k])
	}
}

// shown is the implementation as one judge condition sees it: whole files,
// or only the named functions.
func shown(d definition, read func(string) (string, error)) (map[string]string, error) {
	out := map[string]string{}
	for _, t := range d.impl {
		text, err := read(t.path)
		if err != nil {
			return nil, err
		}
		if t.funcs != nil {
			fs, err := functionsOf(t.path, text)
			if err != nil {
				return nil, err
			}
			text = ""
			for _, fn := range fs {
				if slices.Contains(t.funcs, fn.name) {
					text += fn.text + "\n"
				}
			}
		}
		out[t.path] = text
	}
	return out, nil
}
