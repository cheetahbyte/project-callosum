package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBrokenFunctionReturnsZeroValuesAndStillParses(t *testing.T) {
	src := "package x\n\nfunc (s *Store) Get(id string) (map[string]int, error) {\n\treturn s.m, nil\n}\n\nfunc named() (n int, err error) { return 1, nil }\n\nfunc nothing() { println() }\n"
	fs, err := functionsOf("x.go", src)
	if err != nil || len(fs) != 3 || fs[0].name != "Store.Get" {
		t.Fatalf("functions = %+v, %v", fs, err)
	}
	for _, fn := range fs {
		if _, err := functionsOf("x.go", breakFunction(src, fn)); err != nil {
			t.Errorf("%s: %v", fn.name, err)
		}
	}
	if got := breakFunction(src, fs[0]); !strings.Contains(got, "var zero0 map[string]int; var zero1 error; return zero0, zero1") {
		t.Errorf("broken = %s", got)
	}
}

func TestRewordKeepsConditionsAndDropsNames(t *testing.T) {
	got, err := reword("func TestOld(t *testing.T) {\n\t// why\n\terr := f()\n\tif err != nil {\n\t\tt.Fatal(err)\n\t}\n\tif v := g(); v != 2 {\n\t\tt.Errorf(\"v = %d\", v)\n\t}\n}\n", "TestNew")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"func TestNew(", `expect(t, !(problem != nil), "%v", problem)`, `!(state != 2)`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "why") || strings.Contains(got, "TestOld") {
		t.Errorf("kept the old wording:\n%s", got)
	}
}

func TestEditMustMatchExactlyOnce(t *testing.T) {
	if got, err := apply("a\nb\n", "<<<<\nb\n====\nc\n>>>>\n"); err != nil || got != "a\nc\n" {
		t.Fatalf("got %q, %v", got, err)
	}
	for _, text := range []string{"a\n", "b\nb\n"} {
		if _, err := apply(text, "<<<<\nb\n====\nc\n>>>>\n"); err == nil {
			t.Errorf("%q was edited", text)
		}
	}
}

func TestEmptyVersionAssertsNothing(t *testing.T) {
	got := silence("t.Fatal(err)\nt.Errorf(\"x %d\", 1)\nt.Fatalf(\"y\")\nt.Error(1)\n")
	if strings.Contains(got, "Fatal") || strings.Contains(got, "Error") || strings.Count(got, "t.Logf(") != 2 {
		t.Fatalf("got %s", got)
	}
}

func TestLabellingSampleDoesNotRevealVersions(t *testing.T) {
	var f frozen
	for _, k := range kinds {
		f.Bundles = append(f.Bundles, bundle{Case: "0000-case", Kind: k, Criterion: "It works.", Tests: []string{"func TestX() {}"}})
	}
	out := filepath.Join(t.TempDir(), "labels.json")
	if err := labels(f, out); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out) //nolint:gosec // G304: a file of this test
	if err != nil {
		t.Fatal(err)
	}
	var items []labelItem
	if err = json.Unmarshal(data, &items); err != nil {
		t.Fatal(err)
	}
	if n := len(items); n != len(kinds) {
		t.Errorf("entries = %d", n)
	}
	for _, k := range append(kinds, "0000-case", "mechanical") {
		if strings.Contains(string(data), k) {
			t.Errorf("the sample mentions %q", k)
		}
	}
}
