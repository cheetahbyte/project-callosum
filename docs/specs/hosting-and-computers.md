# Hosting, Connectivity, Computers & Workspaces

Covers local socket hosting, remote paired clients, managed hosting, background services, the public Go client, paired Computers, parallel checkouts, checkout review, and automatic workspace cleanup.

---

## Local Hosted Connectivity

- **Foreground durable host (`callosum host serve`).** Serves HTTP/1.1 + JSON + NDJSON event streams over a private Unix domain socket (`0600` in a `0700` directory, protected by an exclusive lock file). Default socket: `<data dir>/host/<sha256(canonical_workspace)[:16]>.sock`.
- **One owner.** Runs outlive clients; disconnecting never cancels work. On startup, the host records recovery for dead unfinished runs (`interrupted`/`stopped`) without replay. Foreign live runs report `not_owned`. On shutdown, new starts are refused (`shutting_down`) and active runs are cancelled and settled.
- **Endpoints & semantics.**
  - `GET /v1/host` (instance ID, PID, durability, canonical workspace), `GET /v1/runs` (active/stopping snapshots).
  - Start (`request_id`, prompt, optional `conversation_id`, model/effort/skills/attachments/MCP/options): idempotent per request ID (`duplicate` / `request_conflict`); busy conversations return `conversation_busy`.
  - Observe (`after=N`): cursor-based replay from a bounded in-memory log, falling back to an atomic snapshot when outside the window or after restart (`saved`, cursor 0). Slow/stalled observers are dropped without blocking the run.
  - Steer (`POST /v1/runs/{id}/steer`, idempotent) and idempotent Cancel.
- **Program bridge (`callosum host bridge`).** Reads one JSON request on stdin, writes version-1 NDJSON on stdout (`models`, `status`, `list`, `start`, `observe`, `cancel`, `steer`), adding client-side error codes `unavailable`, `uncertain`, and `disconnected`.
- **In-place runtime updates.** A local socket host checks whether its installed binary was replaced and restarts in place once idle (closing admission atomically so active runs, delegated sessions, and jobs finish first).

---

## Remote Clients & Onboarding

- **Opt-in pinned TLS 1.3 (`--listen ADDR`).** Plaintext HTTP is allowed on loopback only; non-loopback requires TLS (self-signed cert generated once and persisted across restarts, or `--tls-cert`/`--tls-key`). Clients pin the exact SHA-256 certificate fingerprint—no TOFU, no proxy/redirect credential forwarding, no secrets in URLs.
- **Paired credentials.** Individual named tokens (`callosum host pair|list|revoke`, or single-use 10-minute invitations via `callosum device invite|redeem` over `POST /v1/enroll`). Server stores only verifiers; names are never reused. Administration is socket-only.
- **Authority & receipts.** A live credential carries the host OS user's authority. Remote start/steer request IDs are scoped per credential (`client:NAME/CREDENTIAL_ID/ID`) so clients cannot adopt or probe each other's receipts, while sharing visibility of the runtime's runs.
- **Subscriptions (`GET /v1/subscribe` WebSocket).** Selective subscriptions by run ID or run list with cursor replay, atomic `reset` snapshots, heartbeat timeouts, and `overloaded` disconnects for slow consumers.
- **Immediate revocation.** Commits before returning, rejects pending/new commands, and closes open streams (`revoked`) without cancelling already-accepted runs.

---

## Managed Hosting & Background Services

- **One personal runtime per OS user.** On Linux, each person gets an unprivileged system account, private `$CALLOSUM_HOME`, hardened systemd unit, and distinct Tailscale-bound listener port (tailnet membership alone grants no access; pinned TLS + device credentials still apply). Stopping a service preserves its data.
- **Soma device sign-in (`callosum soma connect`).** The runtime runs OAuth device flow against Soma requesting an `inference`-scoped token, stores it privately in `soma.json`, and binds it to the issuing endpoint (no redirects). Rejects broader-scope tokens. Clients see only the approval code, link, expiry, and account name.
- **Background services.** Users explicitly install/stop/restart/uninstall a checkout host, Computer hub, or Computer connector via macOS LaunchAgents or Linux systemd (no global supervising daemon). Uninstall preserves keys, pairings, and history. Guided setup enables a hub on a managed Linux host and generates an invitation for a Mac without hand-editing unit files.

---

## Public Go Client *(Proposed, implemented)*

- Importable package (`client/`) wrapping `internal/hosted/transport` so external Go programs (such as Axon) drive local hosts without linking the runtime or SQLite.
- **Capabilities (private socket only; paired clients refused):**
  - Discover answering hosts or launch a workspace's host on demand (lock-elected, outlives launcher).
  - Start, continue, stream with cursor reconnect/snapshot fallback, steer, cancel, and inspect saved work.
  - Opt-in `ask_user` questions, model catalog discovery, paginated tool-operation recovery from work history, and unbounded per-workspace conversation paging.
  - **Terminal parity:** paginated saved turn details + full result fetch, live `Detail` (reasoning + unredacted tool args/results), `ReadOnly` turns (`list`/`read`/`find`/`grep` only), message queue CRUD, subagent listing and single-subagent stop, context headroom & handoff records, registered MCP server attachment, detailed job listings, and [agent background commands](runtime.md#agent-background-commands-proposed-implemented).

---

## Paired Computers

### Pairing, Transport & Trust

- Separate from runtimes ([ADR 0014](../adr/0014-computer-roles.md)): a Computer dials out to one or more runtime hubs over mutual TLS 1.3 with Ed25519 key fingerprints and single-use 10-minute pairing tokens (`callosum computer hub pair` → `callosum computer pair`).
- Pairing is the trust boundary (no per-Computer grants or approvals); the Computer itself enforces which workspaces and capabilities it advertises. No fallback to another Computer or local files on disconnect; interrupted operations settle as `unknown` and are never replayed.

### Capabilities & Tools

- **Discovery (`computer_discover`)** lists paired Computers, capabilities, and exposed workspaces (general `computer connect` mode; legacy preselected `computer hub run` exposes only file tools on one fixed target).
- **Files:** `computer_list`, `computer_read`, `computer_edit` (revision-checked, workspace writer slot, ≤ 1 MiB frame/file), `computer_transfer` (chunked digest-verified copy to a new relative path), and `fs.file` for [reply files](storage-and-tools.md#reply-files).
- **Shell (`computer_shell` / `process.shell`):** runs as the Computer's OS user in the named workspace with standard timeouts/cancellation (not a sandbox; warns on startup).
- **Desktop (`computer_desktop` / `desktop.control`):** Cua Driver actions (launch/list apps, windows, accessibility tree, click, type, screenshot). One controller lock across pairings (released on end/disconnect or 5 m idle). Bounded PNG screenshots are stored privately per run/operation; at most 8 images per request (keeping the latest 4 when exceeded).

### Chat Destination Selection

- For new ordinary chats, choose the owning runtime and where tools execute (local runtime, or a paired Computer + advertised workspace). Precedence: one-chat override → project default → global default.
- Saved conversations always resume on their original owner and machine even if defaults change; unavailable targets refuse before sending rather than falling back locally.

### Disposable Containers *(Opt-in Go API)*

- `Options.Disposable` with `computer.NewDockerDisposable` provisions a container from a preloaded image (no pull, privilege, mounts, or ports) labeled to an owner scope, runs a fixed probe, and supports `InspectDisposable` and `RetireDisposable` by exact verified ID with no retry on uncertain dispatch.

---

## Workspaces & Checkouts

### Parallel Checkouts (`callosum workspace create [--revision REV]`)

- Runtime creates a clean, detached linked Git worktree under `$CALLOSUM_HOME/workspaces/` at `REV` (default `HEAD`), without touching the source checkout's files, index, `HEAD`, or branches. Runs with hooks disabled and ambient `GIT_*` stripped.
- Each checkout has its own writer slot, conversations, and work history. Prints version-1 JSON `{version, path, base, source}`.

### Checkout Review (`callosum review --cwd PATH [--untracked] [--timeout 30s]`)

- Read-only JSON snapshot `{root, head, branch, files: [{path, status, diff, truncated}]}` covering staged + unstaged changes from `HEAD` to working tree (porcelain v2 `XY` status, `--untracked` adds new-file diffs without following symlinks).
- Safe by construction: `--no-optional-locks`, no external diff/textconv/filters/fsmonitor, ambient `GIT_*` dropped. Limits: 256 KiB per diff, 4 MiB total, 500 files, 8 MiB status.

### Automatic Workspace Cleanup

- **Opt-in per project** with chosen local integration branch, grace period (default 24 h), and separate opt-in for deleting the merged local branch. Never touches remote branches, default/integration branches, primary checkouts, or manually created/detached/legacy worktrees—only named worktrees + branches the runtime created together.
- **Merge proof:**
  - *Ancestry merge:* local branch tip is an ancestor of the target (and not still at its creation commit).
  - *Squash merge:* authenticated PR provider proof (GitHub) matching exact local tip SHA, base repo/branch, and reachable merge commit in the local target.
- **Safety & recovery.** Blocks on active/queued work, open managed terminals, locked worktrees, in-progress Git ops, or any dirty/untracked/ignored files. Rechecks at retirement, preserves recoverable checkout contents before retiring the worktree, compare-and-deletes the local ref against the verified tip, and supports **Keep** (exclude) and **Restore workspace**.
