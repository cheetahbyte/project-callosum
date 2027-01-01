package bash

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
)

type parser struct {
	args      string // trs parse arguments
	onFailure bool   // compress also when the command failed
}

const compressTimeout = 2 * time.Second

var parsers = map[string]parser{}

func init() {
	add := func(args string, onFailure bool, commands ...string) {
		for _, c := range commands {
			parsers[c] = parser{args: args, onFailure: onFailure}
		}
	}
	add("git-diff", false, "git diff")
	add("git-status", false, "git status")
	add("git-log", false, "git log")
	add("git-branch", false, "git branch")
	add("git-pull", false, "git pull", "git fetch")
	add("git-commit", false, "git commit")
	add("go-test", false, "go test")
	add("cargo-test", false, "cargo test")
	add("test --runner pytest", false, "pytest", "python -m pytest", "python3 -m pytest")
	add("test --runner jest", false, "jest", "npx jest")
	add("test --runner vitest", false, "vitest", "npx vitest")
	add("test --runner npm", false, "npm test")
	add("test --runner pnpm", false, "pnpm test")
	add("test --runner bun", false, "bun test")
	add("maven", false, "mvn", "./mvnw")
	add("gradle", false, "gradle", "./gradlew")
	add("build", false, "go build", "go vet", "cargo build", "cargo check", "make", "tsc", "npx tsc")
	add("lint", false, "cargo clippy", "eslint", "npx eslint", "ruff", "ruff check", "biome", "npx biome", "golangci-lint")
	add("install", false, "npm install", "npm i", "npm ci", "pnpm install", "pnpm add", "bun install", "pip install", "pip3 install")
	add("deps", false, "npm ls", "pip list", "pip3 list", "cargo tree")
	add("fmt", false, "cargo fmt")
	add("find", false, "find")
	add("ls", false, "ls")
	add("tree", false, "tree")
	add("du", false, "du")
	add("ps", false, "ps")
	add("docker-ps", false, "docker ps")
	add("docker-logs", false, "docker logs")
	add("brew", false, "brew install", "brew upgrade", "brew reinstall")
	add("gh-pr", false, "gh pr list")
	add("gh-pr-view", false, "gh pr view")
	add("gh-pr-checks", false, "gh pr checks")
	add("gh-issue", false, "gh issue list")
	add("gh-run", false, "gh run list")
	add("gh-run-view", false, "gh run view")
	add("gh-api", false, "gh api")
}

// parserFor returns the trs parser for a command whose whole output comes
// from one command that trs has a parser for.
func parserFor(command string) (parser, bool) {
	c := strings.TrimSpace(command)
	c = strings.TrimSpace(strings.TrimSuffix(c, " 2>&1"))
	for strings.HasPrefix(c, "cd ") {
		seg, rest, ok := strings.Cut(c, " && ")
		if !ok || len(strings.Fields(seg)) != 2 {
			return parser{}, false
		}
		c = strings.TrimSpace(rest)
	}
	for _, bad := range []string{"|", ";", "&", "<", ">", "`", "$(", "\n"} {
		if strings.Contains(c, bad) {
			return parser{}, false
		}
	}
	words := strings.Fields(c)
	for n := min(len(words), 3); n > 0; n-- {
		if p, ok := parsers[strings.Join(words[:n], " ")]; ok {
			return p, true
		}
	}
	return parser{}, false
}

var trsVersion struct {
	once sync.Once
	v    string
}

// compress runs trs on the saved output and returns its text when it is
// shorter than the raw output; otherwise text is empty and c says why.
func compress(p parser, path string, raw int64) (string, *core.Compression) {
	c := &core.Compression{Parser: p.args, RawBytes: raw}
	bin, err := exec.LookPath("trs")
	if err != nil {
		c.Fallback = "missing"
		return "", c
	}
	trsVersion.once.Do(func() {
		out, _ := exec.Command(bin, "--version").Output()
		first, _, _ := strings.Cut(string(out), "\n")
		trsVersion.v = strings.TrimSpace(first)
	})
	c.Version = trsVersion.v
	ctx, cancel := context.WithTimeout(context.Background(), compressTimeout)
	defer cancel()
	args := append(append([]string{"parse"}, strings.Fields(p.args)...), "-f", path)
	cmd := exec.CommandContext(ctx, bin, args...) // #nosec G204 -- invokes configured output compressor binary without a shell
	var out bytes.Buffer
	cmd.Stdout = &out
	start := time.Now()
	err = cmd.Run()
	c.Elapsed = time.Since(start)
	text := strings.TrimRight(out.String(), "\n")
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		c.Fallback = "timeout"
	case err != nil || strings.TrimSpace(text) == "":
		c.Fallback = "error"
	case int64(len(text)) >= raw:
		c.Fallback = "larger"
	default:
		return text, c
	}
	return "", c
}
