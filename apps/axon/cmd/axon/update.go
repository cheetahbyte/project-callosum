package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"
)

const (
	modulePath  = "github.com/cheetahbyte/axon"
	packagePath = modulePath + "/cmd/axon"
	// pseudoHash is the length of the commit at the end of a pseudo-version.
	pseudoHash = 12
)

func init() {
	commands["update"] = updateCommand
}

func updateCommand(args []string) int {
	if len(args) > 0 {
		fmt.Fprintln(os.Stderr, "usage: axon update")
		return 2
	}
	if err := update(); err != nil {
		fmt.Fprintln(os.Stderr, "axon update:", err)
		return 1
	}
	return 0
}

// update installs the latest commit of the default branch with go install
// into a directory next to the running binary, then renames the new binary
// over it, so a running instance keeps its file and a failure changes nothing.
func update() error {
	env, err := goEnv()
	if err != nil {
		return err
	}
	latest, err := goRun(env, "", "list", "-m", "-f", "{{.Version}}", modulePath+"@latest")
	if err != nil {
		return err
	}
	current, modified := buildCommit()
	next := versionCommit(latest)
	if next == "" {
		next = latest
	}
	if !modified && (mainVersion() == latest || current != "" && sameCommit(current, next)) {
		fmt.Println("axon is up to date @", short(next))
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	bin, err := os.MkdirTemp(filepath.Dir(exe), ".axon-update-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(bin) }()
	if _, err := goRun(append(env, "GOBIN="+bin), bin, "install", "-ldflags=-s -w", packagePath+"@"+latest); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(bin, "axon"), exe); err != nil {
		return err
	}
	fmt.Printf("axon updated %s to %s\n", short(current), short(next))
	return nil
}

// goEnv is the environment for the go commands: the repository is private, so
// the module is added to GOPRIVATE to skip the public proxy and checksum database.
func goEnv() ([]string, error) {
	private, err := goRun(os.Environ(), "", "env", "GOPRIVATE")
	if err != nil {
		return nil, err
	}
	if private != "" {
		private += ","
	}
	return append(os.Environ(), "GOPRIVATE="+private+modulePath), nil
}

func goRun(env []string, dir string, args ...string) (string, error) {
	cmd := exec.Command("go", args...) // #nosec G204 -- invokes go tool with internal install arguments
	cmd.Env, cmd.Dir = env, dir
	if dir == "" {
		cmd.Dir = os.TempDir()
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("go %s: %v\n%s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

// buildCommit is the commit this binary was built from, and whether its
// checkout had uncommitted changes: the VCS stamp of a build in a checkout,
// or the commit in the pseudo-version of a go install.
func buildCommit() (commit string, modified bool) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "", false
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			commit = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if commit != "" {
		return commit, modified
	}
	return versionCommit(info.Main.Version), false
}

func mainVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		return info.Main.Version
	}
	return ""
}

// versionCommit is the commit of a pseudo-version such as
// v0.0.0-20261114120000-8df2afb1c2d3, or "" for any other version.
func versionCommit(version string) string {
	version, _, _ = strings.Cut(version, "+")
	i := strings.LastIndexByte(version, '-')
	if i < 0 || len(version)-i-1 != pseudoHash {
		return ""
	}
	return version[i+1:]
}

func sameCommit(a, b string) bool {
	n := min(len(a), len(b))
	return n > 0 && a[:n] == b[:n]
}

func short(commit string) string {
	switch {
	case commit == "":
		return "dev"
	case strings.HasPrefix(commit, "v"):
		return commit
	}
	return commit[:min(shortSHA, len(commit))]
}

// checkUpdate only queries the module metadata. Never prompt for credentials
// or advertise a different revision unless it is newer than this build.
func checkUpdate(ctx context.Context) bool {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return false
	}
	commit, dirty := buildCommit()
	if dirty || commit == "" {
		return false
	}
	built := buildTime(info)
	if built.IsZero() {
		return false
	}
	cmd := exec.CommandContext(ctx, "go", "list", "-m", "-json", modulePath+"@latest")
	cmd.Dir = os.TempDir()
	cmd.Env = append(os.Environ(), "GOPRIVATE="+modulePath, "GONOPROXY="+modulePath, "GONOSUMDB="+modulePath, "GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=ssh -o BatchMode=yes", "GCM_INTERACTIVE=never")
	cmd.WaitDelay = 250 * time.Millisecond
	data, err := cmd.Output()
	if err != nil {
		return false
	}
	var latest struct {
		Version string
		Time    time.Time
	}
	if json.Unmarshal(data, &latest) != nil {
		return false
	}
	return newerBuild(commit, built, latest.Version, latest.Time)
}

func buildTime(info *debug.BuildInfo) time.Time {
	for _, s := range info.Settings {
		if s.Key == "vcs.time" {
			t, _ := time.Parse(time.RFC3339, s.Value)
			return t
		}
	}
	// Installed pseudo-versions end in a UTC timestamp and a commit hash.
	v := info.Main.Version
	if versionCommit(v) == "" {
		return time.Time{}
	}
	v, _, _ = strings.Cut(v, "+")
	prefix := v[:len(v)-pseudoHash-1]
	stamp := prefix[strings.LastIndexAny(prefix, ".-")+1:]
	t, _ := time.Parse("20060102150405", stamp)
	return t
}

func newerBuild(commit string, built time.Time, version string, published time.Time) bool {
	return version != "" && published.After(built) && !sameCommit(commit, versionCommit(version))
}
