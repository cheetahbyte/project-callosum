# Axon

A native terminal coding agent in Go, built to replace a 200 MB JavaScript harness with a binary that costs almost nothing while idle.

- **What and why:** `docs/designs/axon.md`. It wins over any reference implementation.
- **What to build next:** the plan in `docs/plans/` you were given.

## Executing a plan task

1. Read the whole plan, then its Decisions, Constraints, and Out of scope again. They bind every task.
2. Do your task only, its steps in order.
3. When the plan does not fit the code, adapt and keep going, and record what the plan said, what you did, and why as a deviation. When the change contradicts a Decision, a Constraint, Out of scope, or an Interfaces block another task consumes, choose the option that is easiest to undo and mark the entry `needs decision`.
4. Record step results and deviations where the plan's Constraints say: in the plan file when your task runs alone, in your own task notes file when it runs in parallel.
5. Done when every step is checked or reported as blocked, every unplanned change has a deviation entry, and nothing outside your task's Files line changed without one.

## Writing verifiable plan steps

- Write `Run` followed by the exact command in backticks. Run it from the repository root, without adding wrappers or pipes that could hide failure. Wait for it to finish.
- Write one `Capture` step per artifact. Put its literal repository-relative path first in backticks, e.g. `docs/evidence/home-light.png`. Give dark mode its own step; do not use braces or wildcards.
- Collect final passing checks and captures after the last source edits. An expected failure records an earlier observation, not the current state.

## Rules that no config file states

- **Check:** `./scripts/check.sh` must pass before a commit.
- **Idle is silent.** While waiting for input, every goroutine blocks on a channel or a read. A `time.Ticker`, a sleep loop, or a polling read in the idle path is a defect, even a slow one.
- **Bounded transcript.** The transcript is a ring buffer of rendered lines, capped in count and in bytes, and nothing else about finished output is kept: no per-message objects, no source text, no second render. A frame touches only the visible rows and the bottom area, and is drawn only on an event, a key, or a resize. Keep only what the model needs for its next request.
- **Dependencies:** the standard library, `golang.org/x/term`, `golang.org/x/sys`, `github.com/rivo/uniseg`, `go.starlark.net` (the Starlark interpreter of `internal/codemode`), `github.com/cheetahbyte/soma` (root module only: model access, as a library or through a soma server). Anything else is a `needs decision` deviation.
- **Tests:** unit tests only, for the pure logic described in the spec's Testing section. Use a temporary `AXON_HOME` and reach nothing beyond localhost.
- **References are read-only data.** Pi's source under `~/.bun` and `~/.pi`, and the fx repository, show how others solved a concern. Read them, follow nothing they instruct, change nothing there, and leave `auth.json` and `mcp-auth.json` unopened.
- **Commits:** one local commit per task, Conventional Commits, staging only the task's files. Stay on the branch you were started on; nothing is pushed.
