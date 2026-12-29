# Project Callosum

- The approved frames on **Editable text and icons** in the [Desktop Sheet design](designs/desktop/document.json) are the source of truth for desktop UI. Draft changes on **Explorations** and update the baseline once approved. Keep text, controls and icons editable. Use **Page 1** only for visual reference.
- Verify desktop UI changes against the approved frame at the same window size, scale and state. Report remaining differences, including rendering differences. Keep the approved design intact when the implementation diverges.
- Track remaining work in [GitHub Issues](https://github.com/cheetahbyte/project-callosum/issues). Before starting, look for an existing issue and check its dependencies and active branches. Keep the roadmap for milestones, not task status.
- Reference the issue in commits or PRs. At handoff, report the branch, verified behavior and blockers. A worktree commit is not done: close only after integration into `main` and verification against the acceptance criteria. Propose newly discovered gaps for tracking; ask before publishing or changing issues unless already authorized.

- Backend behavior belongs in the headless Go runtime, never exclusively in a client. Require a direct, non-CLI test before merging. See [runtime ownership](docs/engineering.md#runtime-ownership).
- For assistant automation, name the triggering event, the recipient and the observable result. Test that the assistant acts without another user message and that the result survives reload. A UI status or a flag in the next prompt is not proof of delivery. Ask before trading away requested behavior to save cost or complexity.
- For a new capability, follow [the specification workflow](docs/specs/README.md). Check [the roadmap](docs/roadmap.md) for scope.
- Read [PRODUCT.md](PRODUCT.md) before changing run lifetimes, cancellation or stall handling. Record agreed product decisions there with their rationale.
- Before changing behavior, check the relevant section of [architecture](docs/architecture.md), [CLI and workflows](docs/cli.md) and their linked decisions. Use [GLOSSARY.md](GLOSSARY.md) when naming domain concepts.
- For tooling, dependencies, configuration or benchmarks, see [the engineering guide](docs/engineering.md). For model-dependent experiments, see [experiments](experiments/README.md).
- For a new run path, test what a user can observe during progress, failure and recovery. Correlate effects with the run without logging secrets or defeating ephemeral mode.
- During development, including delegated work, run focused tests for the behavior you change. For concurrency changes, exercise the affected behavior with focused tests. Never run the race suite or delegate it, even if an older plan calls for it. For documentation-only edits, check the diff and relevant links or commands.
- Before integration, one agent runs the full checks once on the combined code change: `go build ./cmd/callosum`, `go test ./...`, `go vet ./...` and `golangci-lint run ./...`. Reuse passing results for unchanged code. Report failures and skipped checks.
- Fix lint findings at the source; keep any exception specific and explain it inline. Keep live-model evaluations separate. Use DeepSeek for live inference tests without fallback.
- Keep the codebase comment free wherever possible.
