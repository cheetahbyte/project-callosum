# Supervise the existing foreground commands (#14, #13)

**Goal:** [0078](../specs/0078-background-services.md). **Architecture:** native service definitions supervise the existing checkout host, hub or connector. They retain the same owner, state directories, socket and pairing behavior. Never have the desktop own a second execution loop. Avoid a system-wide macOS daemon because GUI automation needs the login session. Each application control invokes an explicit user command, never bootstraps on first run.

## Decisions and constraints

Preserve all existing edits including schema 32 and activity, CI and hooks. No live service-manager writes, no external machines, no installs outside disposable temporary homes, no credentials in files or test output, no commits, no real inference. Use project skills and focused TDD. Coordinator owns docs, scripts, Computer CLI, full checks. Opt in per checkout; do not imply standalone assistant or unrelated command lifetime changes.

## Interfaces

Core package `internal/background` exposes `type Job struct { Role, Executable, Directory, DataDir, DriverDir string; Args []string }` where Role is `hub`, `connector` or `runtime`. Directory is absolute working directory, unique per runtime host, HOME for others. Installation scopes hub and connector once per OS user, runtime by canonical checkout and DataDir. Args exclude executable and are passed verbatim. DataDir is absolute CALLOSUM_HOME for runtime only. DriverDir optionally locates Cua Driver for connector. No captured shell environment. `func Manage(ctx context.Context, action string, job Job) (Status,error)` for install, status, stop, start, restart, uninstall; `Status` JSON `{"installed":bool,"running":bool,"label":string}`. Return a status after changes too. Uninstalled status is success. Expose error on failure, never switch ownership. Use unprivileged user systemd service for Linux; document boot via linger. Managed Linux accounts get an operator systemd example separate from user services.

CLI contract: `callosum runtime ACTION` targets current checkout. `callosum-computer runtime ACTION` targets hub, `callosum-computer computer ACTION` targets connector. All return Status JSON stdout, errors stderr, no shell. For hub install require `--state DIR --listen IP:PORT`; for connector install require repeated `--state DIR --workspace NAME=PATH` like connect. Status/start/stop/restart/uninstall take no extra flags. Desktop discovers sibling callosum-computer next to callosum. No assumptions about process environment. `callosum-computer runtime computers --state DIR` and `runtime pair --state DIR --name NAME` remain the inventory and invite commands.

## Tasks and acceptance

1–4 parallel against the above contracts, task 5 integrates. Test-first per behavior. Name gaps for the parent rather than working around them.

1. Native lifecycle (Go worker). Own `internal/background` only. Test generated macOS and Linux service definitions with real arg escaping, ownership refusals, status, failures and lifecycle against stand-in managers. Use ARGV not shell, reject unrelated paths and root jobs. Use absolute service-manager paths; status should not mutate. Run `go test -race ./internal/background`.
2. Checkout runtime (Go worker). Own cmd/callosum runtime lifecycle commands, host wiring as needed for service check and tests. Existing `host serve` within a checkout on the default Unix socket, no TCP. Match current canonical workspace + data home. Test with temporary roots, including refusal of duplicate owners, cancellation and reconnection. Run `go test ./cmd/callosum -run 'RuntimeService|HostAccess'`. No change to one-shot command semantics.
3. Native controls (Swift worker). Own apps/desktop only. Settings section for installed state and management of local checkout host, hub, and connected Computer list/invite, connector status/control. No automatic installs. Refresh host after changes. Check selections, offline failures, interruption, cancellation and service actions with `swift test --package-path apps/desktop --filter Background`. Refresh user docs in apps/desktop only. Keep other work intact.
4. Computer CLI (coordinator). Own cmd/callosum-computer and packaging. Validate install using the existing pairing/workspace/owner checks and add service dispatch. Test foreground conflict, invalid configuration, lifecycle arguments and old command compatibility. Include helper in release package, preserve verified replacement of v1 and v2 bundles.
5. Coordinator integrates all work, updates operator docs, checks targeted service definitions and cross-builds, runs project checks on combined change. Manual: real login, stop and reconnect on user devices stay with user.

## Review focus

No environment secrets, no implicit network exposure, stable labels for reinstallation, user-service paths with spaces, idempotent status, revocation must not become a restart storm. Uninstall must leave state usable by prior commands.

## Deviations

- The connector CLI requires absolute state paths and resolves workspace paths before saving. To change paired state directories, stop the running foreground connector or service before reinstalling. The CLI installer accepts `--computer` to put the helper in a stable path separately from a login job.
- The macOS packaging layout is now v3. The installer accepts recognized and signed v1/v2 bundles for replacement but only installs a v3 bundle. The CLI and desktop use the same commands; no service starts at install of the app itself.
- Real system managers were not modified. Only status was checked against launchd. Linux managed accounts without a user manager use the system unit example, not the user manager CLI. Real login, crash recovery and the Cua graphical session remain manual verification.
