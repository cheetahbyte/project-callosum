package main

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

type goPackage struct {
	Name         string
	Dir          string
	ImportPath   string
	Imports      []string
	TestImports  []string
	XTestImports []string
}

type selection struct {
	Packages      []string
	BuildPackages []string
	Files         []string
	FullReason    string
}

func documentation(name string) bool {
	return name == "README.md" || name == "CHANGELOG.md" ||
		(strings.HasPrefix(name, "docs/") && strings.HasSuffix(name, ".md"))
}

func classify(names []string) (files []string, fullReason string) {
	for _, name := range names {
		if documentation(name) {
			continue
		}
		if !strings.HasSuffix(name, ".go") || strings.HasPrefix(name, "scripts/") {
			return nil, fmt.Sprintf("%q is a shared, check-runner, or non-Go input", name)
		}
		files = append(files, name)
	}
	sort.Strings(files)
	return files, ""
}

func selectChecks(names []string, packages []goPackage) selection {
	files, reason := classify(names)
	out := selection{Files: files, FullReason: reason}
	if reason != "" || len(files) == 0 {
		return out
	}
	roots := map[string]bool{}
	for _, name := range files {
		dir := path.Dir(name)
		found := false
		for _, p := range packages {
			if p.Dir == dir {
				roots[p.ImportPath], found = true, true
			}
		}
		if !found {
			out.FullReason = fmt.Sprintf("cannot resolve the package for %q (possibly deleted)", name)
			return out
		}
	}
	out.BuildPackages = reverseDependencies(packages, roots, false)
	out.Packages = reverseDependencies(packages, roots, true)
	return out
}

func reverseDependencies(packages []goPackage, roots map[string]bool, tests bool) []string {
	affected := map[string]bool{}
	for name := range roots {
		affected[name] = true
	}
	for changed := true; changed; {
		changed = false
		for _, p := range packages {
			if affected[p.ImportPath] {
				continue
			}
			imports := append([]string(nil), p.Imports...)
			if tests {
				imports = append(imports, p.TestImports...)
				imports = append(imports, p.XTestImports...)
			}
			for _, dependency := range imports {
				if affected[dependency] {
					affected[p.ImportPath], changed = true, true
					break
				}
			}
		}
	}
	return sortedKeys(affected)
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
