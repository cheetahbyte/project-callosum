# GitHub Actions

[Go CI](../.github/workflows/ci.yml) runs on GitHub-hosted Ubuntu runners for pull requests, pushes to `main`, and manual dispatches. On pushes and pull requests, `cli` builds the CLI and review helper and runs normal tests, while `lint` runs vet and golangci-lint. Only manual dispatches also run the full `race` job. Each job uses setup-go’s module and build caches with distinct dependency inputs so they do not compete to save the same cache key. No third-party runner account or repository variable is required.

During development, target the affected packages and tests, for example `go test -race ./internal/hosted -run TestLocalChatDisconnectDoesNotCancel`. Run `go test -race ./...` once on the combined change before integration. Keep caching enabled; use `-count=1` only when a fresh execution is needed.

## Desktop releases

The Mac app is released from a Mac, not from CI. See [its README](../apps/desktop/README.md#releases).

## Local workflow checks

Install [Arbitre](https://github.com/jdx/arbitre) and run `git config --local core.hooksPath .githooks` once per clone. The pre-commit hook checks staged workflow YAML, ignoring unstaged edits. Run `arbitre` to check all workflows. Install ShellCheck for embedded shell checks.
