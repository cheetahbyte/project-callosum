package main

import (
	"reflect"
	"testing"
)

func TestSelectReverseDependencies(t *testing.T) {
	t.Parallel()
	packages := []goPackage{
		{Dir: "internal/tools/edit", ImportPath: "m/edit"},
		{Dir: "internal/agent", ImportPath: "m/agent", Imports: []string{"m/edit"}},
		{Dir: "cmd/axon", ImportPath: "m/cmd", Imports: []string{"m/agent"}},
		{Dir: "internal/testconsumer", ImportPath: "m/testconsumer", TestImports: []string{"m/edit"}},
		{Dir: "internal/externaltest", ImportPath: "m/externaltest", XTestImports: []string{"m/edit"}},
		{Dir: "internal/unrelated", ImportPath: "m/unrelated"},
	}
	got := selectChecks([]string{"README.md", "internal/tools/edit/match.go"}, packages)
	if got.FullReason != "" {
		t.Fatal(got.FullReason)
	}
	want := []string{"m/agent", "m/cmd", "m/edit", "m/externaltest", "m/testconsumer"}
	if !reflect.DeepEqual(got.Packages, want) {
		t.Errorf("test packages = %v, want %v", got.Packages, want)
	}
	if want := []string{"m/agent", "m/cmd", "m/edit"}; !reflect.DeepEqual(got.BuildPackages, want) {
		t.Errorf("build packages = %v, want %v", got.BuildPackages, want)
	}
}

func TestSelectTestOnly(t *testing.T) {
	t.Parallel()
	packages := []goPackage{{Dir: "internal/agent", ImportPath: "m/agent"}}
	got := selectChecks([]string{"internal/agent/agent_test.go"}, packages)
	if got.FullReason != "" || !reflect.DeepEqual(got.Packages, []string{"m/agent"}) {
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
		"internal/prompt/base.md", "internal/tools/edit/testdata/input.txt", "docs/research/probe.go",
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
	got := selectChecks([]string{"internal/tools/edit/deleted.go"}, nil)
	if got.FullReason == "" {
		t.Fatal("deleted package did not select the full suite")
	}
}
