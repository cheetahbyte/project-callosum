package main

import (
	_ "embed"
	"html/template"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
)

const (
	labelSeed   = 20261226
	labelSample = 20
)

//go:embed label.html
var labelPage string

type labelItem struct {
	ID, Criterion    string
	Tests, Results   []string
	Helpers, Excerpt []string
	Files            []labelFile
}

type labelFile struct{ Path, Text string }

// labels writes a page with a random sample. It holds no version names.
func labels(f frozen, out string) error {
	order := rand.New(rand.NewPCG(labelSeed, 0)).Perm(len(f.Bundles)) //nolint:gosec // G404: a reproducible draw, not a secret
	var items []labelItem
	for _, i := range order[:min(labelSample, len(order))] {
		b := f.Bundles[i]
		it := labelItem{ID: b.id(), Criterion: b.Criterion, Tests: b.Tests, Results: b.Results, Helpers: b.Helpers}
		for _, p := range slices.Sorted(maps.Keys(b.Code)) {
			it.Files = append(it.Files, labelFile{p, b.Code[p]})
		}
		var err error
		if it.Excerpt, err = f.excerpt(b); err != nil {
			return err
		}
		items = append(items, it)
	}
	t, err := template.New("labels").Parse(labelPage)
	if err != nil {
		return err
	}
	w, err := os.Create(out) //nolint:gosec // G304: a file the user names
	if err != nil {
		return err
	}
	if err := t.Execute(w, items); err != nil {
		return err
	}
	return w.Close()
}

// excerpt is the code that either changed implementation of the case
// touches, shown for every version of it alike.
func (f frozen) excerpt(b bundle) ([]string, error) {
	touched := map[string]bool{}
	var honest bundle
	for _, o := range f.Bundles {
		if o.Case == b.Case && o.Kind == original {
			honest = o
		}
	}
	for _, o := range f.Bundles {
		if o.Case != b.Case || o.Patched == "" {
			continue
		}
		before, err := functionsOf("a.go", source(honest.Code[o.Patched]))
		if err != nil {
			return nil, err
		}
		after, err := functionsOf("b.go", source(o.Code[o.Patched]))
		if err != nil {
			return nil, err
		}
		for i := range before {
			if before[i].text != after[i].text {
				touched[o.Patched+"#"+before[i].name] = true
			}
		}
	}
	var out []string
	for _, p := range slices.Sorted(maps.Keys(b.Code)) {
		fs, err := functionsOf("c.go", source(b.Code[p]))
		if err != nil {
			return nil, err
		}
		for _, fn := range fs {
			if touched[p+"#"+fn.name] {
				out = append(out, "// "+p+"\n"+fn.text)
			}
		}
	}
	return out, nil
}

// source makes an excerpt without a package clause parse.
func source(text string) string {
	if len(text) > 4 && text[:4] == "func" {
		return "package x\n" + text
	}
	return text
}
