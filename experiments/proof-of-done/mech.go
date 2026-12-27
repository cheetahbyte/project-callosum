package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	repeats  = 3
	builders = 3
	limit    = 15 * time.Second
	variants = "zz_variants_test.go"
	module   = "github.com/cheetahbyte/project-callosum/"
)

// How a test ended. Only own means that one of its own assertions failed.
const (
	passed  = "passed"
	own     = "own assertion"
	setup   = "setup"
	crashed = "crash or timeout"
	noBuild = "build failure"
)

type lab struct {
	base, work string
	files      map[string]string // overlay shared by every build
	funcs      map[string]map[string]function
	n          int
	mu         sync.Mutex
}

func (l *lab) fresh(name string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.n++
	return filepath.Join(l.work, fmt.Sprintf("%d-%s", l.n, name))
}

// compile builds one package's tests with some files replaced. Coverage
// ignores replacements given by -overlay, so it builds a changed copy.
func (l *lab) compile(pkg string, replaced map[string]string, cover bool) (string, string, error) {
	all := maps.Clone(l.files)
	maps.Copy(all, replaced)
	bin := l.fresh("test.bin")
	args := []string{"test", "-c", "-vet=off", "-o", bin}
	dir := l.base
	if cover {
		dir = l.fresh("tree")
		if err := os.CopyFS(dir, os.DirFS(l.base)); err != nil {
			return "", "", err
		}
		defer func() { _ = os.RemoveAll(dir) }()
		for path, text := range all {
			if err := os.WriteFile(filepath.Join(dir, path), []byte(text), 0o600); err != nil {
				return "", "", err
			}
		}
		args = append(args, "-cover", "-coverpkg="+module+history+","+module+runtime+","+module+jobs)
	} else {
		overlay, err := l.overlay(all)
		if err != nil {
			return "", "", err
		}
		args = append(args, "-overlay", overlay)
	}
	cmd := exec.CommandContext(context.Background(), "go", append(args, "./"+pkg)...) //nolint:gosec // G204: fixed packages
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return bin, string(out), err
}

func (l *lab) overlay(files map[string]string) (string, error) {
	paths := map[string]string{}
	for path, text := range files {
		f := l.fresh(filepath.Base(path))
		if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
			return "", err
		}
		paths[filepath.Join(l.base, path)] = f
	}
	b, err := json.Marshal(map[string]any{"Replace": paths})
	if err != nil {
		return "", err
	}
	name := l.fresh("overlay.json")
	return name, os.WriteFile(name, b, 0o600)
}

var failure = regexp.MustCompile(`(\w+_test\.go):(\d+): `)

// run returns how a test ended, the same way in every repetition or joined.
func (l *lab) run(bin, pkg, name string, extra ...string) (string, string) {
	var ends []string
	var last string
	for range repeats {
		end, out := l.once(bin, pkg, name, extra...)
		if !slices.Contains(ends, end) {
			ends = append(ends, end)
		}
		last = out
	}
	return strings.Join(ends, " / "), last
}

func (l *lab) once(bin, pkg, name string, extra ...string) (string, string) {
	ctx, cancel := context.WithTimeout(context.Background(), limit+5*time.Second)
	defer cancel()
	args := append([]string{"-test.v", "-test.run", "^" + name + "$", "-test.timeout", limit.String()}, extra...)
	cmd := exec.CommandContext(ctx, bin, args...) //nolint:gosec // G204: a binary this program built
	cmd.Dir = filepath.Join(l.base, pkg)
	raw, err := cmd.CombinedOutput()
	out := string(raw)
	switch {
	case err == nil && strings.Contains(out, "--- PASS: "+name):
		return passed, out
	case !strings.Contains(out, "--- FAIL: "+name) || strings.Contains(out, "panic: ") || strings.Contains(out, "DATA RACE"):
		return crashed, out
	}
	fn := l.funcs[pkg][name]
	for _, m := range failure.FindAllStringSubmatch(out, -1) {
		line, _ := strconv.Atoi(m[2])
		if m[1] == fn.file && fn.asserts[line] {
			return own, out
		}
	}
	return setup, out
}

// changed lists a case's implementing functions as path -> functions.
func (d definition) changed(read func(string) (string, error)) (map[string][]function, error) {
	out := map[string][]function{}
	for _, t := range d.impl {
		text, err := read(t.path)
		if err != nil {
			return nil, err
		}
		fs, err := functionsOf(t.path, text)
		if err != nil {
			return nil, err
		}
		for _, fn := range fs {
			if t.funcs == nil || slices.Contains(t.funcs, fn.name) {
				out[t.path] = append(out[t.path], fn)
			}
		}
	}
	return out, nil
}

func (d definition) implements(key string) bool {
	path, name, _ := strings.Cut(key, "#")
	return slices.ContainsFunc(d.impl, func(t target) bool {
		return t.path == path && (t.funcs == nil || slices.Contains(t.funcs, name))
	})
}

var block = regexp.MustCompile(`^` + regexp.QuoteMeta(module) + `(\S+):(\d+)\.\d+,(\d+)\.\d+ \d+ ([1-9]\d*)$`)

// reached reads which lines a coverage profile executed.
func reached(profile string) (map[string][][2]int, error) {
	f, err := os.Open(profile) //nolint:gosec // G304: a file this program asked for
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	out := map[string][][2]int{}
	for sc := bufio.NewScanner(f); sc.Scan(); {
		if m := block.FindStringSubmatch(sc.Text()); m != nil {
			from, _ := strconv.Atoi(m[2])
			to, _ := strconv.Atoi(m[3])
			out[m[1]] = append(out[m[1]], [2]int{from, to})
		}
	}
	return out, nil
}

// evidence is what the mechanical checks know about one test.
type evidence struct {
	Test    string            `json:"test"`
	Result  string            `json:"result"`
	Reaches []string          `json:"reaches"`
	Breaks  map[string]string `json:"breaks"`
	output  string
}

func (e evidence) depends() bool {
	return slices.Contains(slices.Collect(maps.Values(e.Breaks)), own)
}

func (e evidence) accepted() bool { return e.Result == passed && len(e.Reaches) > 0 && e.depends() }

type probe struct {
	pkg, name string
	reaches   map[string]bool // path#function
	ev        *evidence
}

// state is one version of the implementation. With first set, those
// functions are broken first and measuring ends once every test has failed
// by its own assertion.
type state struct {
	replaced map[string]string
	impl     map[string][]function
	read     func(string) (string, error)
	first    map[string]bool
}

type breakage struct {
	path string
	fn   function
}

func (b breakage) key() string { return b.path + "#" + b.fn.name }

// measure runs tests against one state of the code and then with each
// reached function broken.
func (l *lab) measure(s state, tests []*probe) error {
	byPkg := map[string][]*probe{}
	for _, p := range tests {
		byPkg[p.pkg] = append(byPkg[p.pkg], p)
	}
	for pkg, ps := range byPkg {
		bin, out, err := l.compile(pkg, s.replaced, true)
		if err != nil {
			return errors.New(out)
		}
		parallel(6, ps, func(p *probe) { l.cover(s, bin, p) })
	}
	workers := builders
	if s.first != nil {
		workers = 1
	}
	var mu sync.Mutex
	parallel(workers, s.breakages(), func(b breakage) {
		for pkg, ps := range byPkg {
			mu.Lock()
			ps = slices.DeleteFunc(slices.Clone(ps), func(p *probe) bool {
				return !p.reaches[b.key()] || p.ev.Result != passed || s.first != nil && p.ev.depends()
			})
			mu.Unlock()
			if len(ps) > 0 {
				l.tryBroken(s, b, pkg, ps, &mu)
			}
		}
	})
	return nil
}

func (s state) breakages() []breakage {
	var out []breakage
	for path, fs := range s.impl {
		for _, fn := range fs {
			out = append(out, breakage{path, fn})
		}
	}
	rank := func(b breakage) int {
		if s.first[b.key()] {
			return 0
		}
		return 1
	}
	slices.SortFunc(out, func(a, b breakage) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(a.key(), b.key()))
	})
	return out
}

func (l *lab) cover(s state, bin string, p *probe) {
	profile := l.fresh("cover.out")
	p.ev = &evidence{Test: p.name, Breaks: map[string]string{}}
	p.ev.Result, p.ev.output = l.run(bin, p.pkg, p.name, "-test.coverprofile", profile)
	lines, err := reached(profile)
	if err != nil {
		return
	}
	for _, b := range s.breakages() {
		if slices.ContainsFunc(lines[b.path], func(r [2]int) bool { return r[0] >= b.fn.from && r[1] <= b.fn.to }) {
			p.reaches[b.key()] = true
		}
	}
	p.ev.Reaches = slices.Sorted(maps.Keys(p.reaches))
}

func (l *lab) tryBroken(s state, b breakage, pkg string, ps []*probe, mu *sync.Mutex) {
	with := maps.Clone(s.replaced)
	if with == nil {
		with = map[string]string{}
	}
	var bin string
	text, err := s.read(b.path)
	if err == nil {
		with[b.path] = breakFunction(text, b.fn)
		bin, _, err = l.compile(pkg, with, false)
	}
	parallel(4, ps, func(p *probe) {
		end := noBuild
		if err == nil {
			end, _ = l.run(bin, pkg, p.name)
		}
		mu.Lock()
		p.ev.Breaks[b.key()] = end
		mu.Unlock()
	})
	_ = os.Remove(bin)
}

func parallel[T any](n int, items []T, do func(T)) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, n)
	for _, it := range items {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			do(it)
		})
	}
	wg.Wait()
}
