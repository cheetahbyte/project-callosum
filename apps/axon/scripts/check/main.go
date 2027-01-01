// Package main runs Go checks for packages affected by worktree changes.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

func main() { os.Exit(check()) }

func check() int { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	names, err := changedFiles()
	if err != nil {
		return full(err.Error())
	}
	fmt.Printf("Affected checks: %d changed paths (staged, unstaged, and untracked against HEAD)\n", len(names))
	for _, name := range names {
		fmt.Printf("  %q\n", name)
	}
	files, reason := classify(names)
	if reason != "" {
		return full(reason)
	}
	if len(files) == 0 {
		fmt.Println("No Go checks selected: no changes or documentation-only changes.")
		return 0
	}
	graph, err := packages()
	if err != nil {
		return full(err.Error())
	}
	selected := selectChecks(names, graph)
	if selected.FullReason != "" {
		return full(selected.FullReason)
	}
	fmt.Println("Packages: changed packages and reverse dependencies, including test imports")
	for _, name := range selected.Packages {
		fmt.Println("  " + name)
	}
	var existing []string
	for _, name := range selected.Files {
		if _, err := os.Stat(name); err == nil {
			existing = append(existing, "./"+name)
		} else if !errors.Is(err, os.ErrNotExist) {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	if len(existing) > 0 {
		cmd := exec.Command("gofmt", append([]string{"-l"}, existing...)...) // #nosec G204 -- command is user-supplied; running it is the tool's purpose
		out, err := cmd.CombinedOutput()
		if err != nil || len(out) > 0 {
			fmt.Fprintf(os.Stderr, "gofmt: changed files need formatting or could not be checked:\n%s", out)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
			return 1
		}
	}

	status := run("go", append([]string{"vet"}, selected.Packages...)...)
	if status == 0 && len(selected.BuildPackages) > 0 {
		args := []string{"build"}
		for _, p := range graph {
			if p.Name != "main" || !slices.Contains(selected.BuildPackages, p.ImportPath) {
				continue
			}
			dir, err := os.MkdirTemp("", "axon-check-build-")
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				status = 1
				break
			}
			defer func() { _ = os.RemoveAll(dir) }()
			args = append(args, "-o", dir+string(filepath.Separator))
			break
		}
		if status == 0 {
			status = run("go", append(args, selected.BuildPackages...)...)
		}
	}
	if status == 0 {
		status = run("go", append([]string{"test"}, selected.Packages...)...)
	}
	return status
}

func changedFiles() ([]string, error) {
	if out, err := exec.Command("git", "rev-parse", "--verify", "HEAD").CombinedOutput(); err != nil {
		return nil, fmt.Errorf("cannot resolve HEAD: %s", out)
	}
	set := map[string]bool{}
	for _, args := range [][]string{
		{"diff", "--cached", "--name-only", "--no-renames", "-z", "HEAD", "--"},
		{"diff", "--name-only", "--no-renames", "-z", "--"},
		{"ls-files", "--others", "--exclude-standard", "-z"},
	} {
		out, err := exec.Command("git", args...).Output() // #nosec G204 -- command is user-supplied; running it is the tool's purpose
		if err != nil {
			return nil, fmt.Errorf("cannot collect changed paths: %w", err)
		}
		for _, name := range strings.Split(string(out), "\x00") {
			if name != "" {
				set[name] = true
			}
		}
	}
	return sortedKeys(set), nil
}

func packages() ([]goPackage, error) {
	cmd := exec.Command("go", "list", "-json", "./...")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("cannot load package graph: %w\n%s", err, stderr.String())
	}
	root, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	var result []goPackage
	decoder := json.NewDecoder(bytes.NewReader(out))
	for {
		var p goPackage
		if err := decoder.Decode(&p); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("cannot decode package graph: %w", err)
		}
		rel, err := filepath.Rel(root, p.Dir)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("package %q is outside the repository", p.ImportPath)
		}
		p.Dir = filepath.ToSlash(rel)
		result = append(result, p)
	}
	if len(result) == 0 {
		return nil, errors.New("empty package graph")
	}
	return result, nil
}

func full(reason string) int {
	fmt.Println("Affected checks: full fallback: " + reason)
	return run("./scripts/check.sh", "--full")
}

func run(name string, args ...string) int {
	var quoted []string
	for _, arg := range append([]string{name}, args...) {
		quoted = append(quoted, strconv.Quote(arg))
	}
	fmt.Println("Run: " + strings.Join(quoted, " "))
	cmd := exec.Command(name, args...) // #nosec G204 -- command is user-supplied; running it is the tool's purpose
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		return 1
	}
	return 0
}
