# GitHub Actions

[Go CI](../.github/workflows/ci.yml) runs on GitHub-hosted Ubuntu runners for pull requests, pushes to `main`, and manual dispatches. It builds the CLI and review helper, runs tests, vet and race checks, and runs golangci-lint. No third-party runner account or repository variable is required.

## Desktop releases

Set the repository variable `HOMEBREW_RELEASE_ENABLED=true` to enable the [macOS workflow](../.github/workflows/homebrew.yml) for future `vX.Y.Z` tags in the private repository. The macOS runner draws from the same GitHub compute allowance at a higher rate. Push only trusted release tags: the job can write releases. It creates a **draft** containing the Apple Silicon ZIP and generated `callosum.rb`. Review both, publish the release, then merge the generated file as `Casks/callosum.rb` on the default branch. The workflow never pushes to `main`. Ad-hoc signing is not notarization; Gatekeeper can still block the app.

## Local workflow checks

Install [Arbitre](https://github.com/jdx/arbitre) and run `git config --local core.hooksPath .githooks` once per clone. The pre-commit hook checks staged workflow YAML, ignoring unstaged edits. Run `arbitre` to check all workflows. Install ShellCheck for embedded shell checks.
