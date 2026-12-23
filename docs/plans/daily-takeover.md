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
