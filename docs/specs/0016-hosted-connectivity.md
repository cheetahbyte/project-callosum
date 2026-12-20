# 0016 — Local hosted connectivity

**Status:** Proposed; library slice implemented, CLI integration pending · **Milestone:** M4.1

A hosted runtime on this machine owns an inference run. Two local clients observe the same run, either can disconnect and resume by cursor, and no reconnect or resend causes a second model request. See the [roadmap](../roadmap.md), [execution ownership](../adr/0003-execution-ownership.md), [run lifecycle](../adr/0006-run-lifecycle.md), [trusted agents](../adr/0011-trusted-agents.md) and [Communication and synchronization](../../README.md#communication-and-synchronization). [Plan](../plans/2026-12-20-hosted.md).

## Contract

The authoritative message contract is [`internal/hosted/wire`](../../internal/hosted/wire/wire.go): HTTP/1.1 with JSON over a Unix domain socket, with a line-delimited JSON stream for events.

- **One owner.** The host owns every run it starts. A run's lifetime derives from the host and the run's deadline, never from a client's request. A starter or observer that disconnects does not cancel or change the run.
- **Start and dedupe.** A start needs a request ID. The same ID with the same prompt reports the existing run (`duplicate`) and starts nothing, also when two starts race. The same ID with a different prompt is `request_conflict`. A start rejected before the run began releases its ID. Deduplication does not make external effects exactly-once.
- **Observe.** Every event has a cursor, starting at 1. `after=N` replays events `N+1…` when the host retains them, then continues live. Without `after`, or when `N` is outside the retained window, the first frame is a snapshot that replaces what the client knew. The stream ends after the frame that reports the run's end. A client that applies frames in order ends with exactly the answer text.
- **Bounded replay.** Per run the host retains a bounded window of recent events (count and text bytes) plus the aggregate for a snapshot. Observers pull from it; there is no per-observer queue. An observer that falls behind gets a snapshot; one that stops reading is dropped after a write timeout. Neither delays the run or other observers.
- **Cancel.** Any client can cancel a run; it is idempotent. The reply shows `stopping`, or `ended` if the run settled first. The outcome is the one the run reports.
- **Local authorization.** Access is filesystem permission only. The socket's directory must be a real directory owned by the effective user with no group or other access; the host refuses otherwise and never changes an existing directory. The socket is mode 0600, guarded by an exclusive lock file so two hosts cannot serve one path; a stale socket is replaced only under that lock. Any process of the same OS user has full access. There is no network listener.
- **Secrets and payloads.** The Soma credential and endpoint stay in the host process. The contract returns no prompt, credential or endpoint; tool and steering events are payload-free metadata; failure messages are the safe ones written by inference. The host logs nothing and retains a prompt only as a hash for dedupe.
- **Ephemeral state.** Runs, cursors and request IDs live in the host's memory. After a host restart every earlier run ID is `unknown_run`: nothing is replayed, and a resent request ID starts a new run. Ended runs are retained up to a limit, then evicted with their request IDs.
- **Shutdown.** The host refuses new starts (`shutting_down`), cancels active runs, waits for them to settle so connected observers receive the outcome, then removes the socket.

## Progress and failure

Clients see `active`, `stopping` and `ended`, the run's progress states, text fragments, payload-free tool and steering metadata, and one outcome with usage and a safe failure. Refusals carry a stable code: `invalid_request`, `unknown_run`, `request_conflict`, `busy`, `shutting_down`, `internal`. The client library distinguishes no host at the socket, a broken stream and a protocol error. It never resends a start on its own; following a run only observes.

## Acceptance cases

Real `inference.Run` through the host against a scripted loopback Soma, two real clients on the socket, gated by channels.

- [x] **Same run, two clients.** Both end with the same text, run ID and `completed`; Soma saw one stream request.
- [x] **Resume by cursor.** A disconnected observer resumes with `after` and receives exactly the missing events, with no snapshot. Resending the start reports the same run; a changed prompt conflicts. Still one stream request.
- [x] **Snapshot fallback.** With a small window, a resume outside it and a fresh observer mid-run each get a snapshot and end with the exact answer.
- [x] **Broken connection.** Following a run across a connection cut reconstructs the exact text.
- [x] **Starter leaves.** The run completes after the starter's connection drops, and a resend finds it.
- [x] **Cancel from another client.** Every observer sees `cancelled`.
- [x] **Restart forgets.** A new host on the same path answers `unknown_run` for the old run; nothing is replayed or sent. While down, clients report the host unavailable.
- [x] **No secrets on the socket.** No frame, snapshot or raw response contains the token, endpoint or prompt, including when Soma echoes the token in an auth failure.
- [x] **Private socket.** Socket 0600, directory 0700; group-accessible directories, non-socket paths and a second host are refused.
- [ ] **CLI.** A `callosum` command serves the host and client commands start, observe and cancel. Pending M3's shared changes.

## Non-goals

- network listeners, TLS, paired credentials, WebSockets and OpenAPI ([0017](0017-remote-clients.md))
- durable hosted runs, work history, continuation, tools, steering or side questions through the host; the wire has the event shapes, but only text-only runs are wired
- replay across a host restart, or persistence of streamed fragments
- starting or supervising the host as a daemon
- per-client identity, or protection from other processes of the same OS user

## Decisions

1. **NDJSON over HTTP on the socket, not WebSockets.** Observation is one-way, and commands are separate idempotent requests. The standard library covers it; a WebSocket would need a dependency this slice may not add. 0017 chooses its own live transport; cursor and snapshot semantics carry over.
2. **Pull from a bounded log, not per-observer queues.** A queue either grows without bound or needs a drop policy per observer. Pulling makes "behind the window" and "reconnect with an old cursor" the same case with the same answer. Cost: a snapshot carries the full answer text, so memory grows with retained answers; only the replay window is bounded.
3. **Text fragments have cursors.** Local observers get gap-free text on resume. 0017 treats streamed text as live-only over the network; the snapshot rule already lets a host shrink the window without changing clients.
4. **Run ID from the run itself.** The host takes the ID from the run's started event, so a later durable run function keeps host and work-history IDs equal.
5. **Filesystem permission is the authorization.** Peer-credential checks would add platform code without a stronger guarantee than a 0600 socket in a 0700 directory for a single-user host.
6. **Dedupe window equals retention.** Request IDs are forgotten with their evicted run and on restart. Durable dedupe belongs with durable hosted runs.
7. **A duplicate start during shutdown is refused** (`shutting_down`) rather than answered with the existing run. The client can observe the run by ID.

## Limitations

In-memory only; text-only runs; any same-user process can start, observe and cancel; a run function that ignores cancellation delays shutdown; darwin and linux only (linux and the other-owner refusal are untested).

Proof: [acceptance](../../internal/hosted/acceptance_test.go), [host](../../internal/hosted/host_test.go), [socket](../../internal/hosted/socket_test.go), [replay window](../../internal/hosted/log_test.go), [client](../../internal/hosted/client/observe_test.go).
