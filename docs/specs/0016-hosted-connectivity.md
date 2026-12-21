# 0016 — Local hosted connectivity

**Status:** Proposed; durable host and `callosum host` CLI implemented, pending integration · **Issue:** [#12](https://github.com/cheetahbyte/project-callosum/issues/12) · **Milestone:** M4.1

A hosted runtime on this machine owns an inference run. Two local clients observe the same run, either can disconnect and resume by cursor, and no reconnect or resend causes a second model request. See the [roadmap](../roadmap.md), [execution ownership](../adr/0003-execution-ownership.md), [run lifecycle](../adr/0006-run-lifecycle.md), [trusted agents](../adr/0011-trusted-agents.md) and [Communication and synchronization](../../README.md#communication-and-synchronization). [Plan](../plans/2026-12-20-hosted.md).

## Contract

The authoritative message contract is [`internal/hosted/wire`](../../internal/hosted/wire/wire.go): HTTP/1.1 with JSON over a Unix domain socket, with a line-delimited JSON stream for events.

- **Two kinds of host.** An in-memory host performs any run function and forgets everything when it stops. A durable host, the one the CLI serves, performs each start as an agent run of the shared runtime, with tools, under the start's request ID, in one explicit workspace and data directory, so its runs are saved in the work history. `GET /v1/host` identifies the owner: a random instance ID per start, its PID, start time, whether it is durable and its canonical workspace. A start that names another workspace is `workspace_mismatch`; nothing is recorded or sent.
- **One owner.** The host owns every run it starts. A run's lifetime derives from the host and the run's deadline, never from a client's request. A starter or observer that disconnects does not cancel or change the run.
- **Start and dedupe.** A start needs a request ID. The same ID with the same prompt reports the existing run (`duplicate`) and starts nothing, also when two starts race. The same ID with a different prompt is `request_conflict`. A start rejected before the run began releases its ID. Deduplication does not make external effects exactly-once.
- **Observe.** Every event has a cursor, starting at 1. `after=N` replays events `N+1…` when the host retains them, then continues live. Without `after`, or when `N` is outside the retained window, the first frame is a snapshot that replaces what the client knew. The stream ends after the frame that reports the run's end. A client that applies frames in order ends with exactly the answer text.
- **Bounded replay.** Per run the host retains a bounded window of recent events (count and text bytes) plus the aggregate for a snapshot. Observers pull from it; there is no per-observer queue. An observer that falls behind gets a snapshot; one that stops reading is dropped after a write timeout. Neither delays the run or other observers.
- **Ongoing work.** `GET /v1/runs` lists the host's runs that have not ended (`active` or `stopping`), oldest first, as snapshots; a client reopened later attaches to any of them by ID.
- **Continuation.** A durable host's start may name a saved conversation of its workspace (`conversation_id`); the runtime runs it as that conversation's next agent run (`runtime.Request.NextTurn`). While the conversation's latest run is live the start is `conversation_busy` and nothing is recorded or sent: it never becomes a follow-up. The conversation is part of what a request ID names, so a resend with another conversation is `request_conflict`. An in-memory host has no conversations (`invalid_request`).
- **Steering.** `POST /v1/runs/{id}/steer` with a request ID and message records steering for a live top-level run of a durable host's workspace through the runtime (`Runtime.Steer`), which applies it before the run's next model request; a tool call requested before it does not start. A resend of the same request ID and message reports the same steering ID (`duplicate`) and records nothing. A run that ended, is finishing or lost its process is `not_steerable`, as is any run of an in-memory host. The message is never echoed; events carry only its ID and phase.
- **Cancel.** Any client can cancel a run; it is idempotent. The reply shows `stopping`, or `ended` if the run settled first. The outcome is the one the run reports.
- **Local authorization.** Access is filesystem permission only. The socket's directory must be a real directory owned by the effective user with no group or other access; the host refuses otherwise and never changes an existing directory. The socket is mode 0600, guarded by an exclusive lock file so two hosts cannot serve one path; a stale socket is replaced only under that lock. Any process of the same OS user has full access. There is no network listener.
- **Secrets and payloads.** The Soma credential and endpoint stay in the host process. The contract returns no prompt, credential or endpoint; tool and steering events are payload-free metadata; failure messages are the safe ones written by inference. The host logs nothing. An in-memory host retains a prompt only as a hash for dedupe; a durable host saves its runs like any durable prompt.
- **Restarts.** Events and cursors live in the host's memory only; ended runs are retained up to a limit, then evicted. After an in-memory host restarts, every earlier run ID is `unknown_run` and a resent request ID starts a new run. A durable host reports a run it does not hold, such as one from before a restart, from the work history as one snapshot (`saved`, cursor 0, the answer text and outcome) and never replays it. A resent request ID that the history accepted reports that run (`duplicate`); with another prompt it is `request_conflict`. When it starts, the host records each dead unfinished run as `interrupted` (`stopped` if its cancellation had been accepted) and never resumes or retries it. A run that is live in another process is reported `not_owned`; the host never takes it over, and refuses to stream or cancel it (`not_owner`).
- **Shutdown.** The host refuses new starts (`shutting_down`), cancels active runs, waits for them to settle so connected observers receive the outcome, then removes the socket.

## Progress and failure

Clients see `active`, `stopping` and `ended`, the run's progress states, text fragments, payload-free tool and steering metadata, and one outcome with usage and a safe failure. Refusals carry a stable code: `invalid_request`, `unknown_run`, `request_conflict`, `not_owner`, `workspace_mismatch`, `conversation_busy`, `not_steerable`, `busy` (also: another agent run or job uses a durable host's workspace), `shutting_down`, `internal`. The client library distinguishes no host at the socket, a broken stream and a protocol error. It never resends a start on its own; following a run only observes.

## CLI

`callosum host serve|start|attach|status|cancel` (see `callosum --help`) is a thin client of this contract.

- `serve` runs a durable host for the current directory, with the normal data directory and settings, in the foreground until Ctrl-C or SIGTERM. It prints the socket, workspace, PID and instance once the socket answers. Nothing starts or backgrounds a host on its own.
- The socket defaults to `<data dir>/host/<first 16 hex digits of SHA-256 of the canonical workspace>.sock`, so every command in one directory finds its host; `--socket` overrides it. A default over the 103-byte limit is refused with that advice.
- `start` always sends the current directory as the workspace and a request ID (default random, printed); it follows the run unless `--detach`. `attach` follows from the latest snapshot or `--after N`; a saved run is shown as saved, not replayed. Ending or interrupting a client never cancels the run. Exit status: 0 completed, 130 cancelled (or a client interrupted while following), 1 otherwise or refused, 2 usage.
- With no host at the socket, client commands say so, suggest `callosum host serve` and start nothing. Output never shows the prompt, token or endpoint.

### Bridge for programs

`callosum host bridge` is the typed client for programs such as the desktop app ([0022](0022-ade.md)); they never parse the other commands' stderr. Run it in the checkout: it finds that workspace's host by the default socket, takes no arguments and never starts a host. It reads exactly one JSON object from stdin, then EOF, and writes NDJSON to stdout; stderr is not part of the contract. Every line has `"version": 1`. Unknown request fields, fields another operation takes, trailing data and a different version are `invalid_request`.

| `op` | Request fields | Lines on success |
| --- | --- | --- |
| `models` | — | `{version, catalog}`: [model discovery](0045-model-discovery.md) on the durable host, socket only |
| `status` | — | `{version, host: HostInfo}` |
| `list` | — | `{version, runs: [Snapshot]}`: the host's runs that have not ended |
| `start` | `request_id`, `prompt`, optional `conversation_id` | `{version, run: Snapshot, duplicate: bool}`, as soon as the run is accepted; the run continues on the host |
| `observe` | `run_id`, optional `after` (cursor) | `{version, frame: Frame}` per frame, the first a snapshot unless `after` is retained, until the frame that reports the run's end |
| `cancel` | `run_id` | `{version, run: Snapshot}` (`stopping` or `ended`) |
| `steer` | `run_id`, `request_id`, `message` | `{version, steering_id}` |

Success exits 0. Any failure writes one `{version, error: {code, message}}` line and exits 1. Codes are the host's, plus `unavailable` (no host serves this checkout: run `callosum host serve` there; nothing was sent), `uncertain` (a start, steer or cancel may have reached the host: resend it with the same request ID) and `disconnected` (the host stopped answering during observe, after short reconnect attempts: observe again with `after` set to the last cursor received). Killing or closing a bridge at any point, including mid-observe, never cancels a run; only `cancel` does. Request IDs make `start` and `steer` safe to resend after a crash or reconnect, also across a host restart; use each request ID for one start or steer only.

## Acceptance cases

Real `inference.Run` through the host against a scripted loopback Soma, two real clients on the socket, gated by channels.

- [x] **Same run, two clients.** Both end with the same text, run ID and `completed`; Soma saw one stream request.
- [x] **Resume by cursor.** A disconnected observer resumes with `after` and receives exactly the missing events, with no snapshot. Resending the start reports the same run; a changed prompt conflicts. Still one stream request.
- [x] **Snapshot fallback.** With a small window, a resume outside it and a fresh observer mid-run each get a snapshot and end with the exact answer.
- [x] **Broken connection.** Following a run across a connection cut reconstructs the exact text.
- [x] **Starter leaves.** The run completes after the starter's connection drops, and a resend finds it.
- [x] **Cancel from another client.** Every observer sees `cancelled`.
- [x] **Restart forgets (in-memory).** A new host on the same path answers `unknown_run` for the old run; nothing is replayed or sent. While down, clients report the host unavailable.
- [x] **No secrets on the socket.** No frame, snapshot or raw response contains the token, endpoint or prompt, including when Soma echoes the token in an auth failure.
- [x] **Private socket.** Socket 0600, directory 0700; group-accessible directories, non-socket paths and a second host are refused.
- [x] **Durable tool run outlives its starter.** A run with a tool call continues after its starter leaves; a late observer catches up from a snapshot.
- [x] **Durable restart.** A new host reports earlier runs from the work history without replay or model requests; a resend is a duplicate, a changed prompt conflicts.
- [x] **Dead and foreign runs.** A dead run is reported interrupted and never resumed; a run live in another process is `not_owned` and never taken over; another workspace is refused.
- [x] **Listing, steering and continuation.** A durable host lists its active run; a turn for the working conversation is `conversation_busy`; steering is recorded once across a resend, reported by the run's events and delivered; after the run ends, steering is `not_steerable` and the refused request continues the same conversation as its second turn, deduplicated on resend and conflicting without its conversation. An in-memory host refuses conversations and steering.
- [x] **Bridge.** Separate processes against one served host, as the desktop runs them: without a host `status` and `start` are `unavailable` and nothing is sent; `start` returns at once; an observer killed mid-run leaves the run listed and active; resending the start is a duplicate; steering is recorded once and reaches the next model request while the tool call requested before it never starts; observing after the last cursor shown follows to `completed`; the conversation continues as a new run; `cancel` ends a run `cancelled`; after a host restart `observe` shows the saved run and `start` is a duplicate, with four model requests in all; invalid requests exit 1 with `invalid_request`.
- [x] **CLI.** Separate processes against one served host: `start --detach`, then `attach` from another client shows tool progress, the exact answer and the outcome; `status` shows the owner and workspace. With the host stopped, clients report no host. A restarted host (new instance) shows the saved result, reports the resend as a duplicate and refuses a changed prompt, with no new model request. Cancel from another client ends the run `cancelled`; an interrupted follower leaves the run active; another directory is refused; a second host on the socket is refused; usage errors exit 2.

## Non-goals

- network listeners, TLS, paired credentials, WebSockets and OpenAPI ([0017](0017-remote-clients.md))
- side questions, follow-ups or delegated runs' progress through the host; it serves top-level agent runs only, new or continuing a conversation
- replay across a host restart, or persistence of streamed fragments and cursors
- starting or supervising the host as a daemon
- per-client identity, or protection from other processes of the same OS user

## Decisions

1. **NDJSON over HTTP on the socket, not WebSockets.** Observation is one-way, and commands are separate idempotent requests. The standard library covers it; a WebSocket would need a dependency this slice may not add. 0017 adds a WebSocket (`github.com/coder/websocket`) for remote clients only; cursor and snapshot semantics carry over.
2. **Pull from a bounded log, not per-observer queues.** A queue either grows without bound or needs a drop policy per observer. Pulling makes "behind the window" and "reconnect with an old cursor" the same case with the same answer. Cost: a snapshot carries the full answer text, so memory grows with retained answers; only the replay window is bounded.
3. **Text fragments have cursors.** Local observers get gap-free text on resume. 0017 treats streamed text as live-only over the network; the snapshot rule already lets a host shrink the window without changing clients.
4. **Run ID from the run itself.** The host takes the ID from the run's started event, so a later durable run function keeps host and work-history IDs equal.
5. **Filesystem permission is the authorization.** Peer-credential checks would add platform code without a stronger guarantee than a 0600 socket in a 0700 directory for a single-user host.
6. **Dedupe follows the run's state.** An in-memory host forgets request IDs with their evicted run and on restart. A durable host also asks the work history, so a resend is recognised after eviction and restart.
7. **A duplicate start during shutdown is refused** (`shutting_down`) rather than answered with the existing run. The client can observe the run by ID.
8. **One foreground host per workspace, found by path.** The default socket is derived from the data directory and the canonical workspace, so clients need no flag or discovery, and hosts for different workspaces do not collide. The user starts and stops the host; a hidden daemon would own work the user cannot see.

## Limitations

Events and cursors are in memory only; a saved run reports only its text, outcome and elapsed time; a durable host forwards only top-level progress, and a run reports its outcome once its delegated runs settled; stopping the host cancels its active runs; any same-user process can start, observe and cancel; a run function that ignores cancellation delays shutdown; darwin and linux only (linux and the other-owner refusal are untested).

Proof: [acceptance](../../internal/hosted/acceptance_test.go), [durable host](../../internal/hosted/durable_test.go), [CLI](../../cmd/callosum/hosted_test.go), [continuation and steering](../../internal/hosted/continue_test.go), [bridge](../../cmd/callosum/bridge_test.go), [smoke `hosted-reconnect` and `hosted-bridge`](../../scripts/daily-smoke.py), [host](../../internal/hosted/host_test.go), [socket](../../internal/hosted/socket_test.go), [replay window](../../internal/hosted/log_test.go), [client](../../internal/hosted/client/observe_test.go).
