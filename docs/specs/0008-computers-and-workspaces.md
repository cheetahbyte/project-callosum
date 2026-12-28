# 0008 — Computers and workspaces

Paired Computers, Computer integration, chat destination selection, parallel checkouts, checkout review, and automatic workspace cleanup.

## Contents

- [Computers (0018)](#computers-0018)
- [Checkout review (0023)](#checkout-review-0023)
- [Parallel checkouts (0035)](#parallel-checkouts-0035)
- [Computer integration (0075)](#computer-integration-0075)
- [Paired Computers (0077)](#paired-computers-0077)
- [Workspace cleanup (0091)](#workspace-cleanup-0091)
- [Chat destination (0097)](#chat-destination-0097)

---

## Computers (0018)

**Status:** Partially implemented · **Milestone:** M5.1 · Issue [#14](https://github.com/cheetahbyte/project-callosum/issues/14)

This document describes the original `computer serve` and `runtime run` file-only workflow. [0077](#paired-computers-0077) extends it with discovery, shell, transfer and desktop control through `computer connect`, without changing existing file-only invocations.

A user explicitly pairs a remote Computer with a Runtime. The Computer dials out and advertises the Capabilities it actually provides. An agent run that selects it can list and read its exposed Workspaces and edit existing text files where the Computer advertises `fs.edit`. See the [architecture](../architecture.md#computers-and-capabilities), [trusted agents](../adr/0011-trusted-agents.md) and [execution ownership](../adr/0003-execution-ownership.md).

### Authority

The Runtime keeps no per-Computer, per-Workspace or per-Capability policy: no Grants, tiers or approvals (ADR 0011). Choosing to pair a Computer is the explicit connection. What it can do is what its operator exposes and it advertises; the Computer enforces that itself, so a mistaken or compromised Runtime cannot reach past the exposed Workspaces. What the Runtime does enforce is authentication, argument validation, bounds, cancellation and honest outcomes.

### Pairing and identity

- Each side has a long-lived key pair and self-signed certificate in its own owner-only state directory. A peer is identified by the SHA-256 fingerprint of its public key.
- The Runtime creates a single-use, expiring pairing (default 10 minutes) naming the Computer. The token carries the Runtime address and fingerprint, a pairing ID and a random secret. The Computer connects over TLS 1.3, verifies the Runtime fingerprint before sending anything, presents its certificate and sends the secret. The Runtime compares it in constant time, consumes the pairing on the first attempt and records the Computer's fingerprint and name. Pending pairings and secrets are never stored.
- Revoking a Computer closes its connection and refuses its identity. A revoked or unknown identity is a terminal error for the Computer process.
- Standard library cryptography only: `crypto/tls` (mutual TLS 1.3), `crypto/x509`, `crypto/ed25519`, `crypto/sha256`, `crypto/subtle`.

### Connection

- The Computer always dials out. After a bounded pre-authentication read the Runtime accepts only a pairing attempt or a hello from a registered fingerprint. Frames are newline-delimited, size-bounded JSON: hello and registered capabilities, operation, progress, cancellation, outcome and keepalive.
- The Computer reconnects with backoff and registers again. A newer connection of the same Computer replaces the older one.

### Capabilities

`--workspace NAME=PATH` explicitly exposes a directory with every operation supported by the Computer: `fs.list` and `fs.read`, plus `fs.edit` on macOS and Linux. Previously, `--workspace` only exposed list and read. There is no separate edit grant or prompt; the Computer process’s OS access still governs what it can write. These reuse [local tools](0003-tools-and-integrations.md#local-tools-0004): paged reads, containment during access and no host paths in operation errors. An edit replaces one unique occurrence in an existing UTF-8 text file, takes the ordinary Workspace writer slot for the edit, and refuses a busy Workspace or stale revision. Files and resulting content are limited to 1 MiB; the complete protocol frame, including escaped JSON arguments, must also fit in 1 MiB. There is no file creation, shell, process or network Capability. The Runtime dispatches an operation only to a connected Computer that currently advertises that Capability on that Workspace. Otherwise it is `denied` and nothing is sent, including edits to older Computers that do not advertise `fs.edit`. The Computer independently refuses an unexposed Workspace, a path escape and any other Capability.

### Execution

- **Selection.** `runtime.Request.Computer` and `ComputerWorkspace` name one paired Computer and one Workspace of it, together or not at all, for one ordinary agent run. `runtime.Options.Computers` supplies the hub; without it the request is refused before anything is recorded or sent. Side questions and follow-ups are refused. Nothing is persisted or restored, and delegated children do not receive it. `callosum computer hub run` selects the pair for a foreground run.
- **Tools.** Only a run that selected a Computer is offered `computer_list(path, offset?)`, `computer_read(path, offset?)` and `computer_edit(path, old, new, revision)`, on exactly that pair. For an edit, pass the revision from the current `computer_read` or a confirmed `computer_edit` of that file. A Computer process restart invalidates its old revisions. Paths are relative; one that leaves the workspace lexically is rejected before dispatch. The model cannot name another Computer or Workspace.
- **Trace.** Each call is an ordinary operation of the run in work history, recorded before dispatch with its outcome and effect. Its operation ID is the Computer operation ID: the hub's diagnostics, the Computer's operation frame and the report returned to the model all carry it. The report (`status`, `operation_id`, `computer`, `workspace`, result or error) is stored like any tool result, only where the run retains context.
- **Statuses.** `ok` is outcome `ok`. A validated edit confirmation returns the changed path and new revision and records effect `confirmed`, without adding a change to the local Workspace file history. `failed`, `denied` and `disconnected` are outcome `error` with effect `none`; nothing was sent for the latter two. `interrupted` (sent, connection lost), an invalid confirmation, and `cancelled` are effect `unknown`: the operation is never replayed and an interrupted result is never masked from the context. A later reconnect does not resume or repeat it. If the model asks again that is a new operation of its own.
- **No fallback.** The Runtime never substitutes another Computer or the local workspace, and does not wait for a disconnected Computer.

### Operator workflow

Build `./cmd/callosum`. Keep the Computer hub and the Computer process running in separate foreground terminals. The following loopback example uses two disjoint owner-only state directories and two existing Workspace directories:

```sh
# Hub machine: explicitly open the Computer listener. No other command listens on TCP.
callosum computer hub serve --state "$HOME/.callosum-hub" --listen 127.0.0.1:7777

# Hub machine (another terminal): issue and redeem a one-time token over stdin.
callosum computer hub pair --state "$HOME/.callosum-hub" --name sample-box |
  callosum computer pair --state "$HOME/.callosum-box"

# Computer side: expose the named Workspace with all supported operations and dial out.
callosum computer serve --state "$HOME/.callosum-box" --workspace "docs=$HOME/sample-docs"

# Hub machine: find the paired ID and confirm that docs is advertised.
callosum computer hub computers --state "$HOME/.callosum-hub"

# A foreground run on the hub machine, with the normal Callosum model settings.
callosum computer hub run --state "$HOME/.callosum-hub" --cwd "$HOME/local-checkout" \
  --computer CMP_ID --computer-workspace docs 'List the selected Computer Workspace and read notes.txt.'

callosum computer hub revoke --state "$HOME/.callosum-hub" --computer CMP_ID
```

For a separate machine, explicitly bind the hub to an interface reachable by the outbound Computer. On a wildcard bind or when the dial address differs, pass `runtime pair --addr HOST:PORT`. Transfer the token privately and feed it to `computer pair` on stdin; never put it in argv, shared files or logs. `runtime pair` writes the credential only to stdout. Keep identity directories out of exposed Workspaces. The hub's local operator socket is owner-only and never exposed over TCP. Any process of the hub OS user can use it.

The local checkout is still the run's ordinary Workspace: local agent tools run as your OS user. `--computer-workspace` names a separate advertised Workspace on the paired Computer, not a local path. Model credentials stay on the run machine. `runtime run` prints the answer on stdout; stderr shows the run ID, remote operation IDs and their recorded outcomes/effects, not tool payloads. Work history uses `CALLOSUM_HOME` (default `~/.callosum`), or `--data DIR` for this invocation. `--retain` opts in to saving model and tool context. Ctrl-C stops the process it is sent to. Stopping the hub or the Computer never replays an operation; if the run loses the hub's confirmation after dispatch, the trace records an unknown effect.

### Acceptance

Proof is `internal/computer` (hub and agent against hand-written peers on loopback) and `internal/runtime/computer_test.go` (real runs against a real agent and scripted peers, all in temporary directories):

- [x] A run lists and reads a paired Computer's Workspace and the operations trace to the run.
- [x] `TestPairedComputerWorkflowAcrossProcesses` in `internal/computercli` pairs and advertises a real loopback Computer, uses a scripted model to list and read the selected Workspace from a separate run process, and matches the result IDs to the durable operations and the operator trace. The fixture uses no external account or model.
- [x] A selected run reads a revision, edits an exposed Workspace, and records the confirmed effect under the run operation. The receiving Computer refuses stale revisions, path escapes and a busy writer slot.
- [x] A disconnect mid-operation is `interrupted` with unknown effect; the Computer sees one operation, even after it reconnects. A missing edit confirmation never counts as success.
- [x] An unavailable Computer never falls back to another Computer or a local file.
- [x] An unadvertised Workspace or Capability is `denied` without reaching the Computer; the Computer refuses escapes and unexposed Workspaces itself.
- [x] Unpaired keys, plain TCP, wrong, reused or expired secrets and a wrong Runtime fingerprint are refused; a revoked Computer cannot reconnect.

### Not yet

Native pairing UI, PTYs, provisioning, key rotation, isolated multi-user access and NAT relays. Reading a remote Workspace is not recorded as a file change.

---

## Checkout review (0023)

**Status:** Proposed · **Milestone:** M8

The desktop ADE shows the uncommitted changes in the exact checkout, often a linked [Git worktree](../adr/0007-git-worktrees.md), before work continues there. See the [roadmap](../roadmap.md).

### Behavior

`callosum-review --cwd PATH [--untracked] [--timeout 30s]` prints one JSON object to stdout:

```json
{"root": "/abs/checkout", "head": "<commit id or empty>", "branch": "<short name or empty>",
 "files": [{"path": "dir/a b.txt", "status": "MM", "diff": "diff --git ...", "truncated": false}]}
```

- `root` is the top level of the work tree that contains PATH. A linked worktree reports its own root. `head` is the full commit ID, or empty on an unborn branch. `branch` is empty when HEAD is detached.
- `files` follows `git status` order. Ignored files are omitted. `path` is relative to `root` and unquoted, so spaces are kept. `status` is Git's porcelain v2 `XY` code (index, then work tree; `.` means unchanged), for example `M.`, `.M`, `MM`, `A.`, `.D`, `R.` or `UU`. Untracked files are `??`.
- `diff` is one patch per path, from HEAD (or the empty tree) to the working tree. It covers staged and unstaged changes together. A rename includes both paths. Binary changes appear as Git's `Binary files ... differ` line.
- Untracked files are listed with an empty diff by default. `--untracked` renders a new-file diff for each one. It reads through the checkout root without following symlinks: a symlink is shown as its target text.

### Safety

The command only reads. It passes `--no-optional-locks`, so Git does not refresh or rewrite the index. It runs no program the repository or user configuration chooses: no external diff (`--no-ext-diff`, `GIT_EXTERNAL_DIFF`), textconv (`--no-textconv`), filter driver (every configured `filter.*` command is cleared, and attributes are read from the empty tree) or fsmonitor hook. It drops inherited `GIT_*` variables so that `GIT_DIR` or `GIT_WORK_TREE` cannot redirect it. Submodules appear as summary lines only.

### Limits and failure

- Each file diff is capped at 256 KiB and all diffs together at 4 MiB. Diffs are produced for the first 500 files. A file whose diff is cut short or left out keeps its path and status and has `truncated: true`. Git output is never read beyond these limits.
- If `git status` output exceeds 8 MiB, or the directory is missing, outside a work tree, or Git fails or times out, the command exits 1. It prints a message to stderr and nothing to stdout. Usage errors exit 2.
- Bytes that are not valid UTF-8 in paths or diffs become U+FFFD in the JSON. This is a known limitation.

### Non-goals

Reviewing committed history, staging, editing or discarding changes, showing ignored files or submodule contents, and the desktop UI itself.

### Acceptance

`go test ./internal/review ./cmd/callosum-review` uses synthetic repositories with isolated Git configuration. The tests cover:

- Staged-and-unstaged, renamed and deleted files, and paths with spaces, inspected from a subdirectory.
- A linked worktree on its own branch, independent of the main checkout.
- Unborn and detached HEAD.
- Untracked files listed without contents by default, rendered on request, symlinks not followed and ignored files omitted.
- Configured external diff, diff command, textconv, clean and smudge filters (from `.gitattributes` and `info/attributes`), fsmonitor and `GIT_EXTERNAL_DIFF` never running. Controlled mutations showed that removing `--no-ext-diff`, `--no-textconv`, filter clearing or the fsmonitor override each fails the test. The empty-tree attribute source and the redundant lock flag are extra layers that no test isolates.
- Inherited `GIT_DIR` and `GIT_WORK_TREE` ignored.
- Per-file, file-count and status-size limits reported as truncation or failure.
- The index left byte-for-byte unchanged with an unchanged modification time.
- The exact JSON keys, exit codes and stderr-only failures of the command.

---

## Parallel checkouts (0035)

**Status:** Proposed; implemented and verified locally (see [Proof](#proof)), not yet seen on screen · **Milestone:** M8 ([#15](https://github.com/cheetahbyte/project-callosum/issues/15), [#19](https://github.com/cheetahbyte/project-callosum/issues/19))

While an agent works in one checkout, the user starts a second assignment in a separate, clean checkout of the same repository, from the desktop app, reviews exactly what it changed and moves between the two. Evidence: [Git worktrees](../adr/0007-git-worktrees.md), the [single-writer rule](../architecture.md#computers-and-capabilities), [trusted agents](../adr/0011-trusted-agents.md), [the ADE](0011-clients.md#native-desktop-ade-0022). The workspace code is adapted from the unmerged `callosum/m5-workspaces` branch (52cd1cf), without its removal.

### User outcome

- **Desktop.** The sidebar's New Checkout button (icon `plus.square.on.square`, below the selected project's checkouts) creates a checkout of the selected one's commit. The new checkout is listed with the project's other checkouts, selected, and opens a new conversation. A refusal is shown with the command's message and changes nothing. Review shows the new checkout's own changes. Selecting a checkout returns to its own conversations and review.
- **Command.** `callosum workspace create [--revision REV]` creates the checkout from the current directory and prints one JSON object and a newline: `{"version":1,"path":"…","base":"<full commit>","source":"…"}`. It contacts no model and needs no `SOMA_*` settings. On failure it prints to stderr only and exits 1. A usage error exits 2.

### Behavior and constraints

- **Runtime owns it.** `Runtime.CreateWorkspace` (`internal/runtime/linked.go`) picks the location (`workspaces/` in the data directory, outside every repository a user works in) and calls `workspace.Provision`. The command only parses arguments and encodes the result; the app only runs the command and navigates. Neither chooses a grant, a shell or a location ([ADR 0011](../adr/0011-trusted-agents.md)).
- **Clean, exact and separate.** The new checkout is a detached linked Git worktree at the full commit `REV` (default `HEAD`) resolved to. It has no modified, untracked or ignored files, even when the source has uncommitted work. `git worktree list` shows it, so the app lists it with no extra interface.
- **The source does not change.** Its files, index, `HEAD` and branches stay as they were. No branch or commit is created. Creating works while an agent run holds the source checkout.
- **A second assignment.** An agent run in the new checkout has its own writer slot, conversations and work history. A second agent run in the busy source is still refused.
- **Git is contained.** Callosum's Git commands run without repository hooks. Ambient `GIT_*` variables such as `GIT_DIR` are ignored. A root inside the repository, its Git directory, any of its checkouts, or reached through a symbolic link or another letter case is refused.
- **Navigation follows the user.** The app selects the new checkout only if the source is still selected when creation ends. If the user moved on, the new checkout is listed but the selection is kept. Only one creation runs at a time.

### Failure

Outside a Git repository, an unknown or option-like revision, a missing or relative data directory, or a root inside the repository: nothing is created and the error says why. If `git worktree add` fails, the reserved directory is removed only while it is still empty.

### Non-goals and gaps

- **No removal.** Neither Callosum nor the app deletes a created checkout. The unmerged branch's removal checks could not exclude a writer outside Callosum changing the checkout between the checks and the delete, so this slice deletes nothing. Remove one with `git worktree remove PATH`, which refuses a dirty checkout.
- **Review covers uncommitted changes only.** `callosum-review` compares against the checkout's `HEAD`. If an agent commits in the new checkout, Review no longer shows those changes against the base. The base is in the JSON, but nothing diffs against it yet.
- No branch management, merging back or pushing. No choice of revision in the app. No record of created checkouts in work history. Checkouts are not tied to a conversation.

### Acceptance

Deterministic, with temporary synthetic repositories, the installed Git and no model unless stated:

1. A created checkout is at the exact requested commit (also an older one, given abbreviated), detached, clean and listed by the source; the source's state, including uncommitted and untracked work, is unchanged; no branch is added.
2. Two created checkouts accept simultaneous writes and commits without seeing each other's files.
3. Each refusal above creates nothing and leaves the source unchanged. Ambient `GIT_DIR` and a `post-checkout` hook have no effect.
4. While an agent run holds the source, the runtime creates a checkout, and a second agent run there (through a loopback provider) writes only there. Its conversation belongs to the new checkout.
5. The command prints the JSON view, reports a refusal on stderr with empty stdout, and rejects other forms as usage errors.
6. The kit runs exactly `workspace create` in the selected checkout and decodes the view. A failing command, a different version and malformed JSON are distinct errors.
7. The app model lists and selects the created checkout with a new conversation. A refusal is shown and changes nothing. A selection changed during creation is kept. Nothing starts without a checkout or a command.
8. Against built binaries (`scripts/desktop-e2e.py`): from the main checkout with uncommitted work, the app creates a checkout. Its review is empty at the main checkout's commit. A confirmed new conversation there writes a file that only its review shows. The main checkout keeps its own changes.

### Proof

- 1–3: `go test ./internal/workspace` (`linked_test.go`).
- 4: `go test ./internal/runtime -run 'CreateWorkspace|CreatedWorkspace'` (`linked_test.go`).
- 5: `go test ./cmd/callosum -run TestWorkspaceCreatePrintsJSON`.
- 6–7: `swift test` in `apps/desktop-old` (`WorkspaceTests`, `WorkspaceCreationTests`).
- 8: `python3 scripts/desktop-e2e.py CALLOSUM CALLOSUM_REVIEW`.
- Controlled mutations each failed the suite: checking out `HEAD` instead of the base, dropping the root check, passing ambient `GIT_*`, reporting the unresolved source, skipping the new conversation, and navigating after the user moved on.

---

## Computer integration (0075)

**Proposed** · #14 · [Computer roles](../adr/0014-computer-roles.md)

For current CLI pairing and general Computer access, see [0077](#paired-computers-0077) and [setup](../computers.md). The native pairing UI below remains proposed.

From the Mac app, choose the runtime that should use a Mac mini and create a Computer invitation. On the mini, confirm the destination and what to contribute. Pairing requires neither a second runtime nor client access to conversations. Show connection state and available capabilities in Computers.

A Computer can contribute resources for a fresh managed workspace without exposing existing personal directories. Separately, its operator may expose an existing checkout. Neither action imports a project. An action targeting that checkout stays bound to it.

At `52b3228`, [0018](#computers-0018) covers outbound pairing, reconnection and bounded file operations on exposed workspaces. Managed workspace creation and running builds are future capabilities. Do not advertise them until supported. Pairing alone is not shell isolation.

**Check:** Pair a mini to one runtime without exposing an existing checkout. Verify no personal directory is listed. Explicitly expose a test checkout and read a fixture from it. Disconnect mid-operation: report uncertainty where necessary, without retrying elsewhere. Revoke pairing and verify reconnection fails. Cancel a fresh pairing before enrollment and verify no new Computer appears.

**Multiple pairings:** Pair the same mini separately with one person's local and hosted runtimes. Where both pairings use `computer connect` under the same OS identity, verify both can use the same guest directory. Do not claim file isolation under shared native execution. Revoke the local pairing and verify the hosted connection still works.

**Resource reporting (proposed):** Show what a Computer can do separately from how busy it is. Report supported operations, platform and relevant tools alongside CPU, memory, GPU and disk capacity and current availability where measurable. Installed software alone does not imply the Computer can run it. Resource readings are estimates, not reservations. Report only aggregate values, not other users' processes.

**Check:** Connect a mini with Xcode installed but no build operation. Confirm Xcode is visible without offering builds. Disconnect it and verify the last readings are marked stale, not treated as idle capacity. An unavailable GPU reading is unknown, not zero.

**Open:** What isolation is required before different people can share a Computer? How are workspace writers and resource limits coordinated, and how is work placed? Automatic scheduling is outside this first pairing check.

---

## Paired Computers (0077)

**Accepted for implementation** · #14 · extends [0018](#computers-0018) and [0075](#computer-integration-0075). At fa4f8fb only `cmd/callosum-computer` offers remote file operations for a preselected target. [Computer roles](../adr/0014-computer-roles.md) separate execution from ownership. A Computer is not a QA service.

Pairing a Computer establishes trust. The operator connects it to one or more personal runtimes. Each agent can discover that runtime’s paired Computers, their current capabilities and workspaces, and name a target for each action. No application allowlists, per-agent permissions, new account, SSH or extra approval prompts. Keep legacy file-only invocations unchanged; starting general access explicitly warns that native execution has the connecting OS account's authority. A workspace is not a shell sandbox. Use a disposable account without sensitive files or shared personal directories.

Support file transfer, shell execution and Cua Driver desktop actions where installed. Let the OS and driver enforce their own boundaries. Keep one controller per desktop across pairings, distinguish busy from lost contact, and release control on stop or disconnect. A cancelled action might have happened. Never retry or silently substitute another Computer. Screenshots are private to the run and operation. Never retain ephemeral data or put image bytes or tool payloads in diagnostics.

**Checks:** use two loopback hubs and one Computer. Transfer a directory, run a command there, launch an app, inspect and interact with a window, capture evidence and confirm another runtime can then use it. Reject conflicting control, unsafe transfers and unpaired requests. Prove cancellation and disconnect without touching a real account or desktop. Manual: on a logged-in macOS 27 Tart guest, exercise the same workflow with a Mac-built .app from local and Linux-hosted chats. Snapshots and provisioning are out of scope.

### Operator contract

See the [setup guide](../computers.md). Each runtime has a separate owner-only Computer hub under its data directory. New ordinary agent runs find `computers/control.sock` there. The hub never receives model credentials. `computer_discover` returns available targets and capability names. The agent chooses an ID per operation. The original, explicitly preselected `runtime run` remains limited to that target and the file tools in 0018.

- Files: `computer_list`, `computer_read` and `computer_edit` keep their existing behavior on the named Computer and workspace. `computer_transfer` sends a local file or directory as bounded chunks, verifies its digest and publishes to a new relative path only. This is a copy, not synchronization. Transfer frames correlate to the initiating operation and are not replayed.
- Processes: `computer_shell` (`process.shell`) runs in the named workspace with the Computer user's OS authority, the local tool timeout and cancellation behavior, and no shell sandbox. Writable operations contend for the workspace writer slot only for the operation, not the pairing lifetime.
- Desktop: `computer_desktop` (`desktop.control`) lists or launches apps, enumerates windows, inspects accessibility, clicks, types and captures a window. An element belongs to its latest inspection. A desktop controller serves one pairing and run at once. Release on run end or disconnect; idle ownership expires after five minutes. It does not close the user's apps. This coordinates desktop actions, not independent processes started through the native shell.
- Screenshots are bounded PNGs passed to the model as images. For a durable run, copies live under the runtime's private `screenshots` directory by run and operation. An authenticated assistant client can read only the screenshots of a turn it can inspect. Opening a conversation does not automatically download them. The model sees at most eight screenshots in a request; exceeding that limit keeps the latest four and replaces earlier images with notes. Later turns receive text results, not the images. Saved copies remain accessible in the originating turn.

### Proof

[Two runtime owners](../../internal/computercli/connect_test.go), [paired CLI transfer](../../internal/computercli/send_test.go), [runtime discovery and tool results](../../internal/runtime/computers_test.go), [desktop driver with scripted responses](../../internal/desktop/driver_test.go), [host screenshot reads](../../internal/hosted/evidence_test.go). A live Tart and Cua Driver walkthrough remains manual.

---

## Workspace cleanup (0091)

**Status:** Accepted · M8 · [#15](https://github.com/cheetahbyte/project-callosum/issues/15)

See what is still using a checkout and let the runtime clean up finished work, even with the desktop closed. Ancestry merges need no model or GitHub connection; squash merges need provider proof.

At `bd8a336`, [runtime provisioning](../../internal/runtime/linked.go) supports detached and named [Git worktrees](../adr/0007-git-worktrees.md). [Parallel checkouts](#parallel-checkouts-0035) deliberately omitted removal: an editor can write after the last clean check. A managed-looking path alone does not establish ownership.

### What the user sees

Open Workspaces in a project. Each row shows the exact checkout path, branch or detached commit, linked chats, current activity and cleanup status. Switching opens that checkout, never a substitute. For example:

| Checkout | Activity | Cleanup |
| --- | --- | --- |
| `fix/sidebar` | Idle | Merged into `main` · retires tomorrow at 09:00 |
| `feat/tabs` | Running tests | In use |
| `fix/login` | Idle | Untracked files |
| `feat/import` | Idle | Tip not contained in `main` |

The Mac overview always shows workspace status. A gear opens automatic cleanup settings. The workspace menu offers **Exclude from automatic cleanup** (Keep) and **Allow automatic cleanup** (Release). Retired checkouts appear under **Archived workspaces**, collapsed by default. **Restore workspace** returns the checkout to its original path and excludes it from further cleanup. A preview never changes Git. Show retirement in progress and record the time, checkout, branch, tip, target and actual outcome, including partial failures. Keep saved chats readable; don't silently resume them elsewhere.

### Defaults

- Off until enabled per project. Choose a local integration branch and a grace period (default 24 hours). Deleting the merged local branch is a separate opt-in. Never delete remote branches, the integration branch, the default branch or the primary checkout.
- Only automate named worktrees and branches the runtime can prove it created together. List manually created, detached and unverifiable legacy worktrees without touching them. No repository-wide branch pruning.
- The running runtime checks eligibility without a desktop client. Start the clock when it first verifies a merge below and all other checks pass. Display the reason for keeping it.
- **Ancestry merge:** the exact local branch tip is an ancestor of the chosen target. A newly provisioned branch still at its starting commit is not evidence of finished work; keep it.
- **Squash merge:** use a trusted pull request provider, initially GitHub. Require authenticated provider proof, not a commit message or branch name, that the head SHA at merge time of a squash-merged pull request equals the exact local tip, its base repository and branch match the project's remote and chosen target, and the resulting merge commit is reachable from the local target. Missing, stale or ambiguous proof keeps the checkout with that reason. A tip changed after the proven head is not merged.
- Reset the countdown on new work, changed tip, changed policy, lost eligibility or uncertain continuity. **Keep** or disabling cleanup cancels pending retirement. Never stop work to make a checkout eligible.

### No lost work

Recheck ownership, checkout identity, branch tip and merge proof at retirement; a squash proof must still name the current tip. Block on active or queued work, open managed terminals, locked worktrees, Git operations in progress, staged, unstaged, untracked or ignored files, or unknown state. Coordinate with new work so it either starts and blocks cleanup or sees the checkout as retired.

Retire the worktree before attempting branch removal. Preserve recoverable checkout contents and Git state against concurrent external writes; a final status check followed by deletion is insufficient. If preservation is unavailable, skip retirement. Show where to recover preserved data. Automatic permanent purging is out of scope.

Only remove the exact verified local ref if still merged and unused elsewhere, using a compare-and-delete against the verified tip so an advanced tip survives. On interruption, cancellation or conflicting Git updates, stop at a safe boundary, retain recovery data and report each completed step. Reconcile actual state after restart; never blindly repeat a deletion.

### Acceptance checks

Use a disposable local repository, a controlled clock and direct runtime calls without a client or credentials. Verify the same statuses in the desktop app.

1. Create two named checkouts with different chats. Switch twice and verify path, branch and chat. Merge one. Confirm preview and default settings leave both untouched.
2. Enable cleanup and branch deletion. Close the app. Verify no change just before the deadline, then retirement of only the merged checkout and its local branch. Reopen: inspect the outcome and read its chat. Repeat with branch deletion disabled; the branch remains.
3. Exercise Keep, an active job, ignored and untracked files, a squash merge without proof, a changed tip and a replaced directory. Confirm a specific reason, no removal and a fresh grace period after eligibility returns.
4. With a controlled provider fixture, retire a squash-merged checkout whose proof matches. Separately refuse proof naming another head, base repository or branch, an unreachable result commit, an unavailable provider and a tip advanced after the proven head (even an empty commit with an identical tree). Also keep a new unused branch at its starting commit.
5. Inject a late file write and separately advance the branch during retirement. Verify the exact bytes remain recoverable and the new tip survives. Interrupt between checkout and branch removal; restart and verify accurate partial status without replay.

### Decision

The user chose to support squash merges, only with the provider proof above. Ancestry merges remain the local, credential-free path.

---

## Chat destination (0097)

**Status:** Accepted for implementation · M8 · extends [coding sessions](0010-projects-and-sessions.md#coding-sessions-0083) and [connections](0007-hosting-and-connectivity.md#topology-0079) · #19

At `7518c14`, the Mac composer labels the destination “This computer”. [Machine selection](../../internal/runtime/session_machine.go) already resolves a paired Computer and workspace, refuses unavailable targets and pins the selection on resume. [Host admission](../../internal/hosted/http.go) rejects remote coding options. Follow the [separate roles](../adr/0014-computer-roles.md) and [owner routing](../adr/0015-unified-client.md) decisions.

### Agreed behavior

For new ordinary chats choose the runtime that owns the conversation, then where its tools execute. The Mac mini is a Computer only: it needs no runtime. An explicitly paired personal runtime is a separate choice. Show that runtime’s own checkout, never imply a local project was copied. Use a Computer’s advertised workspace. No automatic transfer, pairing or sandbox provisioning. A workspace is not an OS sandbox.

Use a one-chat override, then the project default, then the global Mac default. Without saved preferences preserve existing behavior. An explicit local choice restricts tools to the runtime computer. Continue saved work at its owner with the same machine, even if a preference changes. Assistants keep their own routing. Settings and selectors show useful names, distinguish duplicate names and preserve missing choices visibly.

### Runtime proof

[Direct runtime tests](../../internal/runtime/session_machines_test.go) cover discovery and the saved machine. [Paired-client tests](../../internal/hosted/session_machines_test.go) use real loopback pairing, including identical names, disconnection, command cancellation and credential revocation. [The CLI test](../../cmd/callosum/chat_destination_test.go) checks the selected guest receives both shell writes across resume, that the owning checkout stays untouched and that a second client sees the same machine.

[Desktop tests](../../apps/desktop/destination_test.go) cover choosing with the keyboard, global and project defaults after relaunch, a one-chat override, disconnects, wrong-target prevention, steering and stopping. A draft opened from an explicit local checkout stays on this Mac rather than switching to a paired runtime default. Paired runtime chats use that host’s served folder. They do not yet support attachments, skills, queues or side chats.

### Checks

- Select a local runtime and a paired Computer. Verify a real file operation on that target, not in the local checkout. Disconnect and verify the refusal preserves the draft. No silent fallback or blind replay.
- Pick a paired runtime. Only its advertised Computers are valid there. Observe replies, stop a run, reconnect and reopen the saved chat on that exact runtime. Refuse unavailable options before sending. Never treat a remote checkout as a local path.
- Change global and project defaults independently, override a single draft, relaunch, and resume the original conversation without moving it. Test the UI against disposable hosts and scripted inference.
