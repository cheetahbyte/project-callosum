# Project Callosum

## Work Tracking & Handoff

- Track work in [GitHub Issues](https://github.com/cheetahbyte/project-callosum/issues); before starting, check existing issues, dependencies, and active branches. Reference the issue in commits and PRs.
- Propose newly discovered gaps for tracking, and ask before publishing or editing issues unless already authorized.
- A worktree commit is not done: close work only after integration into `main` and verification against acceptance criteria. At handoff, report the branch, verified behavior, and blockers.

## Desktop UI & Design

- Approved frames in [Desktop Sheet design](designs/desktop/document.json) are the source of truth for desktop UI, with one page per app area.
- Before implementing a feature with visual changes, draft it on **Explorations** (never approved) and move approved frames to their area's page. Keep dark and state variants on the same page as the default frame, and keep text, controls, and icons editable.
- Verify desktop UI changes against the approved frame at the same window size, scale, and state. Report remaining differences (including rendering differences) and keep the approved design intact when implementation diverges.

## Runtime & Behavior

- Keep backend behavior in the headless Go runtime, never exclusively in a client, and cover it with a direct, non-CLI test before merging ([runtime ownership](docs/engineering.md#runtime-ownership)).
- For assistant automation, name the triggering event, recipient, and observable result; prove delivery by testing that the assistant acts without another user message and survives reload (a UI status or next-prompt flag is not proof). Ask before trading away requested behavior to save cost or complexity.
- For a new run path, test user-observable progress, failure, and recovery, correlating effects with the run without logging secrets or defeating ephemeral mode.
- Keep the codebase comment-free wherever possible.

## Testing & Verification

- During development (including delegated work and concurrency changes), run focused tests for the changed behavior. Never run or delegate the race suite, even if an older plan calls for it.
- For documentation-only edits, check the diff and relevant links or commands.
- Before integration, one agent runs the full checks once on the combined change: `go build ./cmd/callosum`, `go test ./...`, `go vet ./...`, and `golangci-lint run ./...`. Reuse passing results for unchanged code, and report failures or skipped checks.
- Fix lint findings at the source; keep any exception specific with an inline explanation.
- Keep live-model evaluations separate, using DeepSeek for live inference tests without fallback.

## References

- **New capability / scope**: follow [the specification workflow](docs/specs/README.md) and check [the roadmap](docs/roadmap.md) (milestones and scope only, not task status).
- **Run lifetimes, cancellation, or stall handling**: read [PRODUCT.md](PRODUCT.md) before changing behavior, and record agreed product decisions there with their rationale.
- **Behavior changes & domain naming**: check [architecture](docs/architecture.md), [CLI and workflows](docs/cli.md), and their linked decisions; use [GLOSSARY.md](GLOSSARY.md) for domain concepts.
- **Tooling, dependencies, config, or benchmarks**: see [the engineering guide](docs/engineering.md).
- **Model-dependent experiments**: see [experiments](experiments/README.md).
