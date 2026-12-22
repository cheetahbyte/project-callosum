# 0018 — Computers

**Status:** Partially implemented · **Milestone:** M5.1 · Issue [#14](https://github.com/cheetahbyte/project-callosum/issues/14)

This document describes the original `computer serve` and `runtime run` file-only workflow. [0077](0077-paired-computers.md) extends it with discovery, shell, transfer and desktop control through `computer connect`, without changing existing file-only invocations.

A user explicitly pairs a remote Computer with a Runtime. The Computer dials out and advertises the Capabilities it actually provides. An agent run that selects it can list and read its exposed Workspaces and edit existing text files where the Computer advertises `fs.edit`. See the [README](../../README.md#computers-and-capabilities), [trusted agents](../adr/0011-trusted-agents.md) and [execution ownership](../adr/0003-execution-ownership.md).

## Authority

The Runtime keeps no per-Computer, per-Workspace or per-Capability policy: no Grants, tiers or approvals (ADR 0011). Choosing to pair a Computer is the explicit connection. What it can do is what its operator exposes and it advertises; the Computer enforces that itself, so a mistaken or compromised Runtime cannot reach past the exposed Workspaces. What the Runtime does enforce is authentication, argument validation, bounds, cancellation and honest outcomes.

## Pairing and identity

- Each side has a long-lived key pair and self-signed certificate in its own owner-only state directory. A peer is identified by the SHA-256 fingerprint of its public key.
- The Runtime creates a single-use, expiring pairing (default 10 minutes) naming the Computer. The token carries the Runtime address and fingerprint, a pairing ID and a random secret. The Computer connects over TLS 1.3, verifies the Runtime fingerprint before sending anything, presents its certificate and sends the secret. The Runtime compares it in constant time, consumes the pairing on the first attempt and records the Computer's fingerprint and name. Pending pairings and secrets are never stored.
- Revoking a Computer closes its connection and refuses its identity. A revoked or unknown identity is a terminal error for the Computer process.
- Standard library cryptography only: `crypto/tls` (mutual TLS 1.3), `crypto/x509`, `crypto/ed25519`, `crypto/sha256`, `crypto/subtle`.

## Connection

- The Computer always dials out. After a bounded pre-authentication read the Runtime accepts only a pairing attempt or a hello from a registered fingerprint. Frames are newline-delimited, size-bounded JSON: hello and registered capabilities, operation, progress, cancellation, outcome and keepalive.
- The Computer reconnects with backoff and registers again. A newer connection of the same Computer replaces the older one.

## Capabilities

`--workspace NAME=PATH` explicitly exposes a directory with every operation supported by the Computer: `fs.list` and `fs.read`, plus `fs.edit` on macOS and Linux. Previously, `--workspace` only exposed list and read. There is no separate edit grant or prompt; the Computer process’s OS access still governs what it can write. These reuse [local tools](0004-local-tools.md): paged reads, containment during access and no host paths in operation errors. An edit replaces one unique occurrence in an existing UTF-8 text file, takes the ordinary Workspace writer slot for the edit, and refuses a busy Workspace or stale revision. Files and resulting content are limited to 1 MiB; the complete protocol frame, including escaped JSON arguments, must also fit in 1 MiB. There is no file creation, shell, process or network Capability. The Runtime dispatches an operation only to a connected Computer that currently advertises that Capability on that Workspace. Otherwise it is `denied` and nothing is sent, including edits to older Computers that do not advertise `fs.edit`. The Computer independently refuses an unexposed Workspace, a path escape and any other Capability.

## Execution

- **Selection.** `runtime.Request.Computer` and `ComputerWorkspace` name one paired Computer and one Workspace of it, together or not at all, for one ordinary agent run. `runtime.Options.Computers` supplies the hub; without it the request is refused before anything is recorded or sent. Side questions and follow-ups are refused. Nothing is persisted or restored, and delegated children do not receive it. The dedicated `callosum-computer` adapter selects the pair for a foreground run; `cmd/callosum` and the desktop do not select a Computer yet.
- **Tools.** Only a run that selected a Computer is offered `computer_list(path, offset?)`, `computer_read(path, offset?)` and `computer_edit(path, old, new, revision)`, on exactly that pair. For an edit, pass the revision from the current `computer_read` or a confirmed `computer_edit` of that file. A Computer process restart invalidates its old revisions. Paths are relative; one that leaves the workspace lexically is rejected before dispatch. The model cannot name another Computer or Workspace.
- **Trace.** Each call is an ordinary operation of the run in work history, recorded before dispatch with its outcome and effect. Its operation ID is the Computer operation ID: the hub's diagnostics, the Computer's operation frame and the report returned to the model all carry it. The report (`status`, `operation_id`, `computer`, `workspace`, result or error) is stored like any tool result, only where the run retains context.
- **Statuses.** `ok` is outcome `ok`. A validated edit confirmation returns the changed path and new revision and records effect `confirmed`, without adding a change to the local Workspace file history. `failed`, `denied` and `disconnected` are outcome `error` with effect `none`; nothing was sent for the latter two. `interrupted` (sent, connection lost), an invalid confirmation, and `cancelled` are effect `unknown`: the operation is never replayed and an interrupted result is never masked from the context. A later reconnect does not resume or repeat it. If the model asks again that is a new operation of its own.
- **No fallback.** The Runtime never substitutes another Computer or the local workspace, and does not wait for a disconnected Computer.

## Operator workflow

Build `./cmd/callosum-computer`. Keep the Computer hub and the Computer process running in separate foreground terminals. The following loopback example uses two disjoint owner-only state directories and two existing Workspace directories:

```sh
# Hub machine: explicitly open the Computer listener. No other command listens on TCP.
callosum-computer runtime serve --state "$HOME/.callosum-hub" --listen 127.0.0.1:7777

# Hub machine (another terminal): issue and redeem a one-time token over stdin.
callosum-computer runtime pair --state "$HOME/.callosum-hub" --name sample-box |
  callosum-computer computer pair --state "$HOME/.callosum-box"

# Computer side: expose the named Workspace with all supported operations and dial out.
callosum-computer computer serve --state "$HOME/.callosum-box" --workspace "docs=$HOME/sample-docs"

# Hub machine: find the paired ID and confirm that docs is advertised.
callosum-computer runtime computers --state "$HOME/.callosum-hub"

# A foreground run on the hub machine, with the normal Callosum model settings.
callosum-computer runtime run --state "$HOME/.callosum-hub" --cwd "$HOME/local-checkout" \
  --computer CMP_ID --computer-workspace docs 'List the selected Computer Workspace and read notes.txt.'

callosum-computer runtime revoke --state "$HOME/.callosum-hub" --computer CMP_ID
```

For a separate machine, explicitly bind the hub to an interface reachable by the outbound Computer. On a wildcard bind or when the dial address differs, pass `runtime pair --addr HOST:PORT`. Transfer the token privately and feed it to `computer pair` on stdin; never put it in argv, shared files or logs. `runtime pair` writes the credential only to stdout. Keep identity directories out of exposed Workspaces. The hub's local operator socket is owner-only and never exposed over TCP. Any process of the hub OS user can use it.

The local checkout is still the run's ordinary Workspace: local agent tools run as your OS user. `--computer-workspace` names a separate advertised Workspace on the paired Computer, not a local path. Model credentials stay on the run machine. `runtime run` prints the answer on stdout; stderr shows the run ID, remote operation IDs and their recorded outcomes/effects, not tool payloads. Work history uses `CALLOSUM_HOME` (default `~/.callosum`), or `--data DIR` for this invocation. `--retain` opts in to saving model and tool context. Ctrl-C stops the process it is sent to. Stopping the hub or the Computer never replays an operation; if the run loses the hub's confirmation after dispatch, the trace records an unknown effect.

## Acceptance

Proof is `internal/computer` (hub and agent against hand-written peers on loopback) and `internal/runtime/computer_test.go` (real runs against a real agent and scripted peers, all in temporary directories):

- [x] A run lists and reads a paired Computer's Workspace and the operations trace to the run.
- [x] `TestPairedComputerWorkflowAcrossProcesses` in `cmd/callosum-computer` pairs and advertises a real loopback Computer, uses a scripted model to list and read the selected Workspace from a separate run process, and matches the result IDs to the durable operations and the operator trace. The fixture uses no external account or model.
- [x] A selected run reads a revision, edits an exposed Workspace, and records the confirmed effect under the run operation. The receiving Computer refuses stale revisions, path escapes and a busy writer slot.
- [x] A disconnect mid-operation is `interrupted` with unknown effect; the Computer sees one operation, even after it reconnects. A missing edit confirmation never counts as success.
- [x] An unavailable Computer never falls back to another Computer or a local file.
- [x] An unadvertised Workspace or Capability is `denied` without reaching the Computer; the Computer refuses escapes and unexposed Workspaces itself.
- [x] Unpaired keys, plain TCP, wrong, reused or expired secrets and a wrong Runtime fingerprint are refused; a revoked Computer cannot reconnect.

## Not yet

Native pairing UI, PTYs, provisioning, key rotation, isolated multi-user access and NAT relays. Reading a remote Workspace is not recorded as a file change.
