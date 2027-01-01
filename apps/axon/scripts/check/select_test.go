package main

import (
	"reflect"
	"testing"
)

func TestSelectReverseDependencies(t *testing.T) {
	t.Parallel()
	packages := []goPackage{
		{Dir: "internal/highlight", ImportPath: "m/highlight"},
		{Dir: "internal/tui", ImportPath: "m/tui", Imports: []string{"m/highlight"}},
		{Dir: "cmd/axon", ImportPath: "m/cmd", Imports: []string{"m/tui"}},
		{Dir: "internal/testconsumer", ImportPath: "m/testconsumer", TestImports: []string{"m/highlight"}},
		{Dir: "internal/externaltest", ImportPath: "m/externaltest", XTestImports: []string{"m/highlight"}},
		{Dir: "internal/unrelated", ImportPath: "m/unrelated"},
	}
	got := selectChecks([]string{"README.md", "internal/highlight/lexer.go"}, packages)
	if got.FullReason != "" {
		t.Fatal(got.FullReason)
	}
	want := []string{"m/cmd", "m/externaltest", "m/highlight", "m/testconsumer", "m/tui"}
	if !reflect.DeepEqual(got.Packages, want) {
		t.Errorf("test packages = %v, want %v", got.Packages, want)
	}
	if want := []string{"m/cmd", "m/highlight", "m/tui"}; !reflect.DeepEqual(got.BuildPackages, want) {
		t.Errorf("build packages = %v, want %v", got.BuildPackages, want)
	}
}

func TestSelectTestOnly(t *testing.T) {
	t.Parallel()
	packages := []goPackage{{Dir: "internal/tui", ImportPath: "m/tui"}}
	got := selectChecks([]string{"internal/tui/screen_test.go"}, packages)
	if got.FullReason != "" || !reflect.DeepEqual(got.Packages, []string{"m/tui"}) {
		t.Fatalf("selection = %+v", got)
	}
}

func TestSelectDocumentation(t *testing.T) {
	t.Parallel()
	for _, names := range [][]string{nil, {"README.md", "CHANGELOG.md", "docs/checks.md", "docs/designs/a.md"}} {
		got := selectChecks(names, nil)
		if got.FullReason != "" || len(got.Files) != 0 || len(got.Packages) != 0 {
			t.Fatalf("selection for %v = %+v", names, got)
		}
	}
}

func TestSelectConservativeFallback(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		"go.mod", "go.sum", "go.work", "AGENTS.md", "scripts/check.sh", "scripts/check/select_test.go",
		"internal/tui/help.md", "internal/highlight/testdata/input.txt", "docs/research/probe.go",
		".github/workflows/check.yml", "unknown.txt",
	} {
		t.Run(name, func(t *testing.T) {
			got := selectChecks([]string{name}, nil)
			if got.FullReason == "" {
				t.Fatalf("%s did not fall back to the full suite: %+v", name, got)
			}
		})
	}
}

func TestSelectDeletedOrUnresolvedPackage(t *testing.T) {
	t.Parallel()
	got := selectChecks([]string{"internal/highlight/deleted.go"}, nil)
	if got.FullReason == "" {
		t.Fatal("deleted package did not select the full suite")
	}
}
