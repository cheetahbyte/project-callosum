# Daily use, from 999d2b1

- Streaming owner: existing .worktrees/stream desktop views and tests, verify Swift delivery, scroll, interrupt and reconnect against 0076. Integrate first.
- Session owner: .worktrees/options, 0081, CLI and Go project session launch, placement and controls. Audit CLI first. Test parallel isolated checkouts and refusal directly and through CLI.
- Question owner: .worktrees/questions, 0082, Go question lifecycle, inference tool, delivery and desktop choices. Test routed answers, failures and reload. Keep additions separate from session launch logic; coordinate any shared registration edits at integration.
- Each owner records spec and decision before new behavior, adds focused tests and runs relevant race checks. Lead owns index, combined desktop and Go checks before main. No dependency between questions and new launch options: route using existing originating chat.

## Single CLI (a06f415)

Use `callosum computer setup [--stdin]`, `callosum computer <connector verb>` and `callosum computer hub <runtime verb>`. Do not overload the unrelated `callosum runtime` checkout service. Same stdio, security and exit behavior. Existing services can invoke the same binary under the old basename with legacy arguments.

- Lead: cmd/callosum dispatch, move cmd/callosum-computer handlers to internal/computercli, Go service argv in internal/background and internal/computer, public CLI docs. Verify setup/connect/hub workflow, service lifecycle, combined tests.
- Desktop owner: apps/desktop, scripts/desktop-*, scripts/build-desktop.sh and mise.toml. Use unified argv and one executable, retain old bundle upgrade path. Swift tests/packaging checks.
- Server owner: internal/managed, cmd/callosum/server*, scripts/server.sh, scripts/install*.sh and docs/managed-hosting.md. Use unified argv, preserve legacy service upgrades with basename compatibility. Verify hub workflow, installer smoke.

## Correction: coding sessions (d02ebc8, #19)

- Runtime owner: ordinary conversation creation and persistence in internal/runtime and internal/history, plus sqlc.yaml. Own migration 0034. Support both direct and assistant-created conversations; ordinary resume inherits settings and stays on target. Verify direct reload and refusal tests. Coordinate interface with assistant owner.
- Assistant owner: internal/runtime/assistant_chat_work*, internal/runtime/project_chat*, internal/inference session tools and assistant-only history queries. Same-project parallel starts, links and proactive reports, assistant monitoring, steering, continuation and cancellation for the same conversations. Use runtime owner's shared settings seam. Verify direct tests and races.
- Desktop owner: apps/desktop only. Normal new chat composer and sidebar, concurrent sessions and controls; test Swift command contract and behavior. CLI owner: cmd/callosum only, expose session creation as ordinary prompt with --name --worktree --revision --branch --machine alongside standard model flags. Verify real CLI.
- Lead: glossary, spec, documentation, tour, integration tests and PR. No other owner commits. All collaborate in feat/daily-use; do not overwrite concurrent changes.

## Session authority (#9; baseline 229e100)

- Delegation owner: internal/inference, internal/delegation, internal/runtime/tree.go and delegation tests. Explicit worker/lead roles on existing delegate tool; maintain compatible validation and durable results. Focused race tests.
- Authority owner: local shell OS protections for runtime data and control, in internal/localtools and its workspace constructors, internal/runtime/runtime.go. No broad build or network ban. Document limitations; verify commands directly.
- Lead: nested launch refusal in CLI and shell environment contract, integrated assistant→coding→lead→worker proof, docs and full checks. No schema change. Collaborate on same tree; no agent commits.

## Background chats (#19, 2efc835)

- Hosted coding owner: internal/hosted and cmd/callosum/bridge.go, private local start fields name, worktree, revision, branch, machine; snapshot workspace, dedup and resume from original host. Direct tests for disconnect, refusal and observation. No new remote authority.
- Swift coding owner: apps/desktop only. Route ordinary and configured sends over host bridge, remove foreground UI and client ownership. Keep navigation, observation and Stop. Verify Swift tests.
- CLI owner: cmd/callosum ordinary prompt/resume and interactive clients, transport to running host. Keep supported options and explicit cancel, no fallback after errors. Verify with a real host.
- Lead: local assistant and project chat lifetime, docs, combined verification. All shared root, no branch changes or agent commits.
