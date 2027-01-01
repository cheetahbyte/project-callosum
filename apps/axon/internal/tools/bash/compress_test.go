package bash

import "testing"

func TestParserFor(t *testing.T) {
	cases := []struct {
		command   string
		args      string
		onFailure bool
		ok        bool
	}{
		{"go test ./...", "go-test", false, true},
		{"  go test -run X ./internal/...", "go-test", false, true},
		{"go test ./... 2>&1", "go-test", false, true},
		{"cd internal && go test ./...", "go-test", false, true},
		{"cd a && cd b && git status", "git-status", false, true},
		{"python -m pytest -x", "test --runner pytest", false, true},
		{"npx jest", "test --runner jest", false, true},
		{"./gradlew build", "gradle", false, true},
		{"go build ./...", "build", false, true},
		{"cargo clippy -- -D warnings", "lint", false, true},
		{"git diff --stat", "git-diff", false, true},
		{"gh pr view 12", "gh-pr-view", false, true},
		{"gh pr", "", false, false},
		{"rg foo", "", false, false},
		{"grep -n x f", "", false, false},
		{"cat f", "", false, false},
		{"go testx", "", false, false},
		{"gotest", "", false, false},
		{"", "", false, false},
		{"git status && git diff", "", false, false},
		{"go test ./... | tail", "", false, false},
		{"go test; echo", "", false, false},
		{"go test $(ls)", "", false, false},
		{"go test `ls`", "", false, false},
		{"go test <in", "", false, false},
		{"go test > out", "", false, false},
		{"go test\necho", "", false, false},
		{"cd && go test", "", false, false},
		{"cd a b && go test", "", false, false},
	}
	for _, c := range cases {
		p, ok := parserFor(c.command)
		if ok != c.ok || p.args != c.args || p.onFailure != c.onFailure {
			t.Errorf("parserFor(%q) = %+v, %v; want {args:%s onFailure:%v}, %v", c.command, p, ok, c.args, c.onFailure, c.ok)
		}
	}
}
