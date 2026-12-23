# GitHub Actions

[Go CI](../.github/workflows/ci.yml) runs on GitHub-hosted Ubuntu runners for pull requests, pushes to `main`, and manual dispatches. Three jobs run in parallel: `cli` builds the CLI and review helper and runs the normal tests, `race` runs the full race suite, and `lint` runs vet and golangci-lint. All three should pass before merging. Each job uses setup-go’s module and build caches with distinct dependency inputs so they do not compete to save the same cache key. No third-party runner account or repository variable is required.

During development, target the affected packages and tests, for example `go test -race ./internal/hosted -run TestLocalChatDisconnectDoesNotCancel`. Run `go test -race ./...` once on the combined change before integration. Keep caching enabled; use `-count=1` only when a fresh execution is needed.

## Desktop releases

Set the repository variable `HOMEBREW_RELEASE_ENABLED=true` to enable the [macOS workflow](../.github/workflows/homebrew.yml) for future `vX.Y.Z` tags in the private repository. The macOS runner draws from the same GitHub compute allowance at a higher rate. Push only trusted release tags: the job can write releases. It creates a **draft** containing the Apple Silicon ZIP and generated `callosum.rb`. Review both, publish the release, then merge the generated file as `Casks/callosum.rb` on the default branch. The workflow never pushes to `main`. Ad-hoc signing is not notarization; Gatekeeper can still block the app.

## Local workflow checks

Install [Arbitre](https://github.com/jdx/arbitre) and run `git config --local core.hooksPath .githooks` once per clone. The pre-commit hook checks staged workflow YAML, ignoring unstaged edits. Run `arbitre` to check all workflows. Install ShellCheck for embedded shell checks.
