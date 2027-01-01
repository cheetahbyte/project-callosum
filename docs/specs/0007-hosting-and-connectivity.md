# 0007 — Hosting, connectivity and runtime supervision

Local hosted connectivity, remote clients, background chats, desktop runtime readiness, background services, managed hosting, client onboarding, multi-runtime desktop, personal workflows, and topology.

## Contents

- [Local hosted connectivity (0016)](#local-hosted-connectivity-0016)
- [Remote clients (0017)](#remote-clients-0017)
- [Personal workflows across clients (0040)](#personal-workflows-across-clients-0040)
- [Home server (retired) (0071)](#home-server-retired-0071)
- [Managed hosting (0072)](#managed-hosting-0072)
- [Client onboarding (0073)](#client-onboarding-0073)
- [Multi-runtime desktop (0074)](#multi-runtime-desktop-0074)
- [Background services (0078)](#background-services-0078)
- [Topology (0079)](#topology-0079)
- [Background chats (0085)](#background-chats-0085)
- [Desktop runtime readiness (0086)](#desktop-runtime-readiness-0086)
- [Proposed · Public Go client](#proposed--public-go-client)
- [Web interface](#web-interface)

---

## Local hosted connectivity (0016)

**Status:** Proposed; durable host and `callosum host` CLI implemented, pending integration · **Issue:** [#12](https://github.com/cheetahbyte/project-callosum/issues/12) · **Milestone:** M4.1

A hosted runtime on this machine owns an inference run. Two local clients observe the same run, either can disconnect and resume by cursor, and no reconnect or resend causes a second model request. See the [roadmap](../roadmap.md), [execution ownership](../adr/0003-execution-ownership.md), [run lifecycle](../adr/0006-run-lifecycle.md), [trusted agents](../adr/0011-trusted-agents.md) and [Communication and synchronization](../architecture.md#communication-and-synchronization). [Plan](../plans/2026-12-20-hosted.md).

### Contract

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

### Progress and failure

Clients see `active`, `stopping` and `ended`, the run's progress states, text fragments, payload-free tool and steering metadata, and one outcome with usage and a safe failure. Refusals carry a stable code: `invalid_request`, `unknown_run`, `request_conflict`, `not_owner`, `workspace_mismatch`, `conversation_busy`, `not_steerable`, `busy` (also: another agent run or job uses a durable host's workspace), `shutting_down`, `internal`. The client library distinguishes no host at the socket, a broken stream and a protocol error. It never resends a start on its own; following a run only observes.

### CLI

`callosum host serve|start|attach|status|cancel` (see `callosum --help`) is a thin client of this contract.

- `serve` runs a durable host for the current directory, with the normal data directory and settings, in the foreground until Ctrl-C or SIGTERM. It prints the socket, workspace, PID and instance once the socket answers. Nothing starts or backgrounds a host on its own.
- The socket defaults to `<data dir>/host/<first 16 hex digits of SHA-256 of the canonical workspace>.sock`, so every command in one directory finds its host; `--socket` overrides it. A default over the 103-byte limit is refused with that advice.
- `start` always sends the current directory as the workspace and a request ID (default random, printed); it follows the run unless `--detach`. `attach` follows from the latest snapshot or `--after N`; a saved run is shown as saved, not replayed. Ending or interrupting a client never cancels the run. Exit status: 0 completed, 130 cancelled (or a client interrupted while following), 1 otherwise or refused, 2 usage.
- With no host at the socket, client commands say so, suggest `callosum host serve` and start nothing. Output never shows the prompt, token or endpoint.

#### Bridge for programs

`callosum host bridge` is the typed client for programs such as the desktop app ([0022](0011-clients.md#native-desktop-ade-0022)); they never parse the other commands' stderr. Run it in the checkout: it finds that workspace's host by the default socket, takes no arguments and never starts a host. It reads exactly one JSON object from stdin, then EOF, and writes NDJSON to stdout; stderr is not part of the contract. Every line has `"version": 1`. Unknown request fields, fields another operation takes, trailing data and a different version are `invalid_request`.

| `op` | Request fields | Lines on success |
| --- | --- | --- |
| `models` | — | `{version, catalog}`: [model discovery](0002-configuration-and-models.md#model-discovery-0045) on the durable host, socket only |
| `status` | — | `{version, host: HostInfo}` |
| `list` | — | `{version, runs: [Snapshot]}`: the host's runs that have not ended |
| `start` | `request_id`, `prompt`, optional `conversation_id` | `{version, run: Snapshot, duplicate: bool}`, as soon as the run is accepted; the run continues on the host |
| `observe` | `run_id`, optional `after` (cursor) | `{version, frame: Frame}` per frame, the first a snapshot unless `after` is retained, until the frame that reports the run's end |
| `cancel` | `run_id` | `{version, run: Snapshot}` (`stopping` or `ended`) |
| `steer` | `run_id`, `request_id`, `message` | `{version, steering_id}` |

Success exits 0. Any failure writes one `{version, error: {code, message}}` line and exits 1. Codes are the host's, plus `unavailable` (no host serves this checkout: run `callosum host serve` there; nothing was sent), `uncertain` (a start, steer or cancel may have reached the host: resend it with the same request ID) and `disconnected` (the host stopped answering during observe, after short reconnect attempts: observe again with `after` set to the last cursor received). Killing or closing a bridge at any point, including mid-observe, never cancels a run; only `cancel` does. Request IDs make `start` and `steer` safe to resend after a crash or reconnect, also across a host restart; use each request ID for one start or steer only.

### Acceptance cases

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

### Non-goals

- network listeners, TLS, paired credentials, WebSockets and OpenAPI ([0017](#remote-clients-0017))
- side questions, follow-ups or delegated runs' progress through the host; it serves top-level agent runs only, new or continuing a conversation
- replay across a host restart, or persistence of streamed fragments and cursors
- starting or supervising the host as a daemon
- per-client identity, or protection from other processes of the same OS user

### Decisions

1. **NDJSON over HTTP on the socket, not WebSockets.** Observation is one-way, and commands are separate idempotent requests. The standard library covers it; a WebSocket would need a dependency this slice may not add. 0017 adds a WebSocket (`github.com/coder/websocket`) for remote clients only; cursor and snapshot semantics carry over.
2. **Pull from a bounded log, not per-observer queues.** A queue either grows without bound or needs a drop policy per observer. Pulling makes "behind the window" and "reconnect with an old cursor" the same case with the same answer. Cost: a snapshot carries the full answer text, so memory grows with retained answers; only the replay window is bounded.
3. **Text fragments have cursors.** Local observers get gap-free text on resume. 0017 treats streamed text as live-only over the network; the snapshot rule already lets a host shrink the window without changing clients.
4. **Run ID from the run itself.** The host takes the ID from the run's started event, so a later durable run function keeps host and work-history IDs equal.
5. **Filesystem permission is the authorization.** Peer-credential checks would add platform code without a stronger guarantee than a 0600 socket in a 0700 directory for a single-user host.
6. **Dedupe follows the run's state.** An in-memory host forgets request IDs with their evicted run and on restart. A durable host also asks the work history, so a resend is recognised after eviction and restart.
7. **A duplicate start during shutdown is refused** (`shutting_down`) rather than answered with the existing run. The client can observe the run by ID.
8. **One foreground host per workspace, found by path.** The default socket is derived from the data directory and the canonical workspace, so clients need no flag or discovery, and hosts for different workspaces do not collide. The user starts and stops the host; a hidden daemon would own work the user cannot see.

### Limitations

Events and cursors are in memory only; a saved run reports only its text, outcome and elapsed time; a durable host forwards only top-level progress, and a run reports its outcome once its delegated runs settled; stopping the host cancels its active runs; any same-user process can start, observe and cancel; a run function that ignores cancellation delays shutdown; darwin and linux only (linux and the other-owner refusal are untested).

Proof: [acceptance](../../internal/hosted/acceptance_test.go), [durable host](../../internal/hosted/durable_test.go), [CLI](../../cmd/callosum/hosted_test.go), [continuation and steering](../../internal/hosted/continue_test.go), [bridge](../../cmd/callosum/bridge_test.go), [smoke `hosted-reconnect` and `hosted-bridge`](../../scripts/daily-smoke.py), [host](../../internal/hosted/host_test.go), [socket](../../internal/hosted/socket_test.go), [replay window](../../internal/hosted/log_test.go), [client](../../internal/hosted/transport/observe_test.go).

---

## Remote clients (0017)

**Status:** Proposed, with the [decisions](#decisions) below recorded. Transport and [operator access](#operator-access) are implemented on the M4.1 host; the OpenAPI contract and full acceptance are [still needed](#integration-still-needed). · **Issue:** [#13](https://github.com/cheetahbyte/project-callosum/issues/13) · **Milestone:** M4.2

From a second machine, start, observe, steer and stop a durable run hosted by a running Callosum runtime, while a local client watches the same run. A client can drop the connection, reconnect and catch up without duplicating work or silently missing outcomes. Builds on M4.1 hosted runs (a private Unix socket, specified separately). See the [roadmap](../roadmap.md), [execution ownership](../adr/0003-execution-ownership.md), [run lifecycle](../adr/0006-run-lifecycle.md), [trusted agents](../adr/0011-trusted-agents.md) and [Communication and synchronization](../architecture.md#communication-and-synchronization).

### Relationship to M4.1

This spec adds an authenticated network transport to the runtime that M4.1 delivers. It depends only on M4.1 providing one owning runtime per hosted run and an application interface for commands, queries and live activity. It does not specify how that runtime is started, supervised, locked or structured. Where M4.1 already defines a command's validation, lifecycle or idempotency over the socket, the network transport inherits it unchanged. The transports differ in authentication and receipt attribution, not in which shared work an authorized client can address. If M4.1 lands different semantics, revise this spec before acceptance rather than building a second set. In particular, events, cursors, snapshots and replay are M4.1's: this spec adds no second event model.

### Contract

- **Opt-in listener.** The runtime accepts network clients only when the user configures a listen address. Plaintext HTTP is allowed only on loopback, the same rule as `SOMA_URL`. A non-loopback address needs TLS, or the runtime refuses to start the listener and reports why. The socket and embedded use continue to work without a listener.
- **No external services.** No Callosum account, relay, hosted identity provider, certificate authority or telemetry. The user supplies reachability between machines, for example a VPN or an SSH tunnel. Callosum does not depend on either.
- **Pinned transport.** The runtime serves standard TLS 1.3 with a self-signed certificate that it creates once and keeps across restarts. Users may supply their own certificate and key instead. A client accepts exactly the certificate whose SHA-256 fingerprint it was enrolled with. There is no trust on first use: a client without a fingerprint cannot connect, and never learns one from the connection. If the certificate does not match, the handshake fails and the client sends nothing of the request, the `Authorization` header included. A client does not send its secret over plaintext, through a proxy or to a redirect target. Replacing the certificate means enrolling every client again.
- **Paired clients.** On the runtime's machine, under its OS user, the user creates a named client credential. Callosum shows the enrollment once: the client name, the secret and the certificate fingerprint. The user carries it to the client over a channel they already trust. Callosum stores only a verifier and the name. Users can list credentials and revoke them individually. A name is never reused, even after revocation, so that an actor in history stays unambiguous. A client sends its secret in the `Authorization` header for HTTP requests and for the WebSocket upgrade, never in a URL. A missing, unknown or revoked credential, or a secret in a URL, is refused with no command accepted. Credentials are individual: there are no shared secrets, roles or accounts.
- **One interface, one owner.** HTTP with JSON carries commands and queries. A WebSocket carries live subscriptions. Both are described by machine-readable contracts (OpenAPI and typed message schemas, per the [engineering guide](../engineering.md)). Every request reaches the owning runtime, which applies the same validation, authorization and lifecycle rules as for socket and embedded clients. Clients never open the store, never own a run and never take one over. Disconnecting a client never cancels work.
- **Commands.** Commands start a prompt or continuation, ask, steer and stop. Each needs a request ID. Acceptance and its deduplication record commit together. A remote client's request IDs are scoped to its paired credential. Work history displays them as `client:NAME/CREDENTIAL_ID/ID`. Resending the same command under the same ID from the same client returns the original receipt and the run's current state, and sends nothing, also across reconnects and host restarts. Reusing the ID with different input is refused. A receipt lookup by request ID cannot adopt or reveal another credential's command or a socket command, even when a socket ID resembles an attributed remote ID. Concurrent duplicates yield one acceptance. State-dependent actions carry an expected revision and report a stale conflict. This doesn't apply to ordinary messages, and steering keeps its own ordering rules from [0013](0001-execution-and-recovery.md#follow-ups-and-steering-0013). Deduplication does not make external effects exactly-once.
- **Authority.** A live credential carries the authority of the runtime's OS user, the same as a socket client. Agents are [trusted by default](../adr/0011-trusted-agents.md): there are no permission tiers or tool ceilings, and a remote run gets the same tools as a local one. Paired clients share the same runtime: any can list active runs, query and observe a named run, steer or cancel it, or continue a named conversation, subject to normal runtime lifecycle and residency rules. Request ID scoping is not run visibility or write authorization, a sandbox, or an agent trust level. The credential decides who may connect, not what an accepted run may do; protect it like an SSH key. Accepted remote commands include `client:NAME` in their attributed receipt keys. The displayed request ID is not a proof of provenance. Revocation, refusals of revoked credentials and pairing are recorded with the actor, never with secret values.
- **Selective subscriptions.** On one socket, a client subscribes to runs it names or to the runtime's run list, and can unsubscribe. It receives nothing else. Every event carries a cursor, as in M4.1. The typed messages are in [`internal/hosted/wire`](../../internal/hosted/wire/remote.go).
- **Cursor reconnect.** Replay follows M4.1: the runtime keeps a bounded window of each run's events in memory, streamed reply text included. To resubscribe, the client sends its last applied cursor. The runtime sends the events after it exactly once, in order, then live events. If it cannot replay from that cursor, it sends an explicit `reset` instead, with a fresh snapshot bound to a cursor and then the events after it. A snapshot replaces what the client knows about the run, accumulated text included. Reasons include a cursor outside the retained window, a cursor from another runtime, or a changed filter. A runtime restart always resets: cursors do not survive it. Taking the snapshot and handing off to live events is atomic: an event committed in the meantime is neither lost nor duplicated. A reset says that intermediate notifications were not recovered.
- **Slow consumers.** Each connection has a bounded output queue, filled by subscriptions that pull from each run's log. A subscription whose queue is full when the run's retained window moves past what it still has to send disconnects the client as `overloaded`; it then recovers by cursor or reset. A write that stays blocked past the host's write timeout drops the connection without a reason. A slow client never blocks, slows or drops work for the run or other clients.
- **Liveness.** The runtime pings each subscription socket with a bounded timeout and drops one that does not answer (`heartbeat_timeout`). Client reconnects use bounded, jittered backoff. A client shows `disconnected`, not a run state. A lost connection proves neither termination nor permission to act.
- **Revocation.** Revocation commits before it returns. After that, the runtime rejects requests with that credential and accepts no command from it, including commands already received but not yet accepted. It closes that credential's open sockets with a `revoked` reason and discards their queued output. Commands accepted before revocation, and their runs, are not cancelled; stopping them is a separate command. A command whose acceptance is in progress when revocation starts is accepted, and revocation returns after it. Other clients are unaffected.

### Progress and failure

Clients see connection state, subscription resets with reasons, run lifecycle including `stopping` and `stopped`, operations with `effect=unknown` where applicable, and refusal codes. The codes are M4.1's, plus `unauthenticated` and `revoked` for requests, and the close reasons `revoked`, `overloaded`, `heartbeat_timeout` and `shutting_down` for subscription sockets. If the runtime dies, every client reports `disconnected`. Recovery follows [0010](0001-execution-and-recovery.md#recovery-0010) when an owner next starts. A client never infers an outcome and never resubmits automatically.

### Acceptance cases

Use real processes over loopback TCP, and use TLS for the non-loopback rule. Use a gated, scripted Soma provider and a temporary store. Synchronize on provider requests and barriers, not sleeps. Count provider requests and effects.

- [ ] **Two clients, one run.** A socket client and a network client observe the same run with identical ordered retained events and the same outcome. A steer from the network client is delivered once.
- [ ] **Lost acknowledgement.** Drop the connection after a start command is sent and before the response. A resend under the same ID returns the original run, with one provider request. Two concurrent duplicates make one run. Reusing the ID with a changed prompt is refused. The same ID from another client starts that client's own run and reveals no other receipt. A remote start or steer and a socket command with an actor-shaped ID get distinct receipts, including across restart.
- [ ] **Cursor catch-up.** Disconnect during a tool and reconnect with the last cursor. Missed retained events arrive once, followed by live events, with no duplicates.
- [ ] **Reset.** A cursor outside the retained window and a runtime restart each yield `reset` with a snapshot that includes the reply text so far. With a barrier during snapshot creation, an event committed there appears exactly once.
- [ ] **Slow consumer.** A stalled reader is disconnected with `overloaded`, while the run and the other client proceed on schedule.
- [ ] **Revocation.** Revoking a credential closes its open socket. A new request with it is refused. A command held at a barrier before acceptance is not accepted. A run it started earlier continues. History records the revocation. The secret appears in no log, store row or history output.
- [ ] **Authentication and transport.** A missing or wrong secret, or a secret in the query string, is refused. Plaintext on a non-loopback address refuses to start. A server with another certificate receives no request and no `Authorization` header.
- [ ] **Ownership.** Disconnecting every client leaves the run working. A remote stop goes `stopping` to `stopped`. Killing the runtime shows `disconnected`, with no takeover, and a later owner records recovery.

None is checked yet, because each requires real processes. In one process over loopback TLS, [the tests](../../internal/hosted/remote_test.go) prove: a socket client and a remote subscription see identical events, the outcome and the run list; a lost acknowledgement, concurrent duplicates, a changed prompt, and the same ID from another client and from the socket; start and steering receipt isolation between TLS clients and the local socket, including actor-shaped local IDs and durable restart, with the actor in the history's request ID; catch-up from a cursor, unsubscribing, and resets for another instance and for a cursor outside the window; a stalled subscriber closed `overloaded` while the other keeps pace; revocation closing the subscription socket (`revoked`) and the events stream, refusing new requests and a start held before acceptance, while the run it started completes for the other client and no secret is stored or listed; a pinned client sending nothing to another certificate, and refusals of missing, wrong and URL credentials. Steering receipts are covered; steering delivery over the remote transport, revision conflicts, remote stop, kill and recovery are not.

### Non-goals

These are out of scope: browser and messaging clients and CORS (M9), multiple users or roles, offline mutation queues, synchronization between runtimes, the remote computer protocol (M5), file streaming, relays or public-internet hardening, remote ephemeral runs, replay that survives a runtime restart, permission tiers or tool ceilings per credential, certificate rotation without enrolling clients again, and push notifications.

### Decisions

1. **TLS without a CA.** Standard Go TLS with a self-signed certificate, identified by the SHA-256 of the certificate. The fingerprint reaches the client in the enrollment, out of band; there is no trust on first use. No cryptography of our own. Plaintext stays limited to loopback, because a mistyped address would otherwise send the bearer secret in clear.
2. **No remote grant ceiling.** An earlier draft gave each credential a tool ceiling. [ADR 0011](../adr/0011-trusted-agents.md) removed client-selected grants: a client chooses no trust level, and a ceiling would turn an ordinary remote prompt into text-only work. A stolen credential is therefore as powerful as the runtime's user; pinned TLS, individual credentials and immediate revocation are the protection.
3. **Cursor source.** In memory, as M4.1 does, with streamed text in the retained window, and a reset after a restart. Deriving cursors from committed history would survive a restart but would be a second event model beside M4.1's. Revisit if resets after restart prove costly.
4. **Request ID scope.** The host and work history use the same receipt key for remote starts and steering: a reserved U+001F marker followed by `client:NAME/CREDENTIAL_ID/ID`. Raw request IDs reject control characters; socket and embedded IDs remain unchanged. The marker is not shown in history output. No schema migration is needed. Old `client:NAME/ID` records are ambiguous with local IDs; they remain readable and are not matched by new remote retries. Resending a preview-era remote request can therefore start new work. Explicit access to a run by run ID is separate from looking up a receipt by request ID.
5. **Revocation and accepted work.** Revocation rejects new work and closes streams. Accepted work is not cancelled, because access and lifecycle are separate decisions; a user who wants the work gone stops it.

### Implemented so far

- [`internal/remote`](../../internal/remote/remote.go): the listener rule, the stable self-signed certificate and its fingerprint; pairing with a secret shown once, a stored verifier, listing and a registry that survives a restart; a client that sends nothing to a server with another certificate, over plaintext or to a redirect target, and cannot be built without a fingerprint; refusal of missing, malformed, unknown and revoked credentials and of secrets in a URL; revocation ordered against acceptance.
- `hosted.Host.ServeRemote` serves the host's routes and `GET /v1/subscribe` (WebSocket) to paired clients on a listener the caller supplies. The host opens no network listener by itself. Commands are accepted under the registry; start and steering receipt keys are scoped to the paired credential without restricting access to shared runs.
- `client.NewRemote` and `Client.Subscribe`: the typed client over pinned TLS, with the socket client's methods and reconnecting `Follow` (jittered backoff), and the subscription socket.
- [Acceptance tests](../../internal/hosted/remote_test.go) run in one process over loopback TLS against a real host, registry and certificate, with a gated run function and, for restarts, a durable runtime with a scripted Soma.

### Operator access

`callosum host serve` remains socket-only. To serve both the socket and pinned TLS, explicitly pass a bind address on each start. Start on loopback unless you intend to expose the host on another interface:

```sh
callosum host serve --listen 127.0.0.1:8443
```

To invite a Mac, run `callosum device invite mac` on the host in the same checkout (or pass `--socket PATH` before the name). Use a specific listener address reachable from the Mac, not loopback for another machine. Transfer the invitation privately. It works once for ten minutes, ends on host restart and is replaced by inviting the same name again. `callosum device redeem` reads it on stdin and returns the secret enrollment including `address` on stdout. The client pins the certificate before sending the invitation secret. Only `POST /v1/enroll` accepts that secret instead of a paired credential.

Alternatively, for manual credential transfer, in another terminal on the host machine, in the same checkout (or using the same `--socket PATH`):

```sh
(umask 077; callosum host pair browser > browser-enrollment.json)
callosum host list
callosum host revoke browser
```

Use a new private enrollment file, outside the checkout. `pair` returns JSON with `name`, `token` and `fingerprint` exactly once. Transfer it securely to the client with the `https://` endpoint reported by the host. Do not copy the token into arguments, URLs or logs. If enrollment output is lost, list and revoke the credential, then pair under a fresh name. The remote connection never offers administration, even to a paired client. Revocation ends that client's streams without stopping accepted work or affecting another client.

The host keeps `<socket>.tls.crt`, `<socket>.tls.key` and, on first pairing, `<socket>.clients.json` in the private socket directory. Use the same socket path to keep pins and revocations across restarts. To supply an existing certificate and key instead, give `--tls-cert /absolute/cert.pem --tls-key /absolute/key.pem` with `--listen`. Replacing the cert invalidates existing pins. Both transports stop with the foreground owner. Neither deployment configuration nor workspace files start a listener automatically. Treat paired clients as having your OS user's authority.

[D-access tests](../../internal/hosted/access_test.go) verify optional loopback TLS beside the socket, socket-only administration, live individual revocation, and stable pins and revocations across restart. [CLI tests](../../cmd/callosum/hosted_access_test.go) exercise the local commands separately.

### Integration still needed

- browser and messaging enrollment consumers (separate increments under [0040](#personal-workflows-across-clients-0040));
- recording pairing, revocation and refusals of revoked credentials in work history (accepted commands are attributed through their request ID);
- the OpenAPI contract and generated message schemas; the Go types in `internal/hosted/wire` are authoritative until then;
- automatic resubscription with backoff for the subscription socket, and a client-side heartbeat;
- the acceptance cases with real processes, and the remaining cases (expected revisions, asking, remote stop as `stopping` then `stopped`, kill and recovery).

### Evidence

Lessons from earlier projects. The source was reviewed but not run, and the Axon and Crumble citations were spot-checked.

- Hand the snapshot off to live events under one lock: axon@b2a3713 `internal/rpc/hub.go` (`Hub.handleJoin`, `TestHubLateJoinAndTakeover`). A fix for live notes being lost during a history load: cortex-ng@735c842 `9bc9f91`, `internal/app/live_unit_test.go`.
- A snapshot restores state, not missed notifications: crumble@4b00d6f0 `apps/server/src/contract/api-contract.ts` (event streams without replay). cortex-ng-chat@33664b1 `internal/crumble/stream_test.go` (`TestChatStreamReconnectsWithoutRefetching`).
- Test reconnect timers at their real defaults: cortex-ng-chat `9c2ddea` fixed a 45 s idle limit that behaved as 8.1 s.
- A retry reuses the logical command, and changed content under the same ID is refused: crumble `apps/server/src/bots/bots-submissions.ts` (`send`). cortex-ng-chat `internal/crumble/client_test.go` (`TestSendRetriesWithSameRequestID`).
- Serialize dispatch, and don't let a duplicate answer consume the next question: axon `internal/rpc/questions_test.go` (`TestQuestionLostAcknowledgmentReplayLeavesLaterQuestionOpen`).
- Use bounded per-peer queues and drop the peer, not the runtime: axon `internal/rpc/transport.go` (`outputQueue.send`, `TestTransportOverflowCountsInFlightAndStopsWriting`).
- Revocation that only rejects later requests leaves open streams live: crumble `apps/server/src/app/multi-user.test.ts` tests HTTP rejection after logout, not stream closure.

---

## Personal workflows across clients (0040)

Proposed integration gates for M5–M9. An explicit owner stays alive; no hidden daemon, auto-publish or replay. Agents remain trusted (ADR 0011); remote credentials authenticate a client, not a tool policy.

A. A returning user can follow future assistant results without polling manually. Watch the current checkout, emit each new terminal work ID once per connection, suppress preexisting work. No prompt or memory content. A quiet interval must not launch inference.

B. Ask one assistant about its active work and continue an identified responsibility's exact conversation. Never guess between ambiguous targets or silently steer an unrelated run. Search previously saved assistant work by scoped attribution without copying raw history into model context. No implicit memory writes.

C. Pair an explicitly started computer, inspect it from an actual execution and see the operation trace. A separately managed disposable environment has its own identity and lifetime, survives a client disconnect and can be retired only by verified identity. Do not equate checkouts with computers.

D. An authenticated browser and messaging client can observe and continue a hosted conversation. Use stable IDs and exact revision pins, no automatic retry after uncertain dispatch. Revoke clients individually; reconnect without starting another run. Never log secrets, never expose an unauthenticated network listener. Keep deployment explicit and local-first.

These are independently testable increments, not claims that all of personal memory, computer control or omnichannel access is complete.

### C-disposable — managed container proof (#16)

The headless Go runtime is opt-in via `Options.Disposable`. Construct the provider
with `computer.NewDockerDisposable`: supply an absolute Docker CLI path, a
stable owner scope unique on the selected Docker engine, and the full ID of a
trusted, preloaded Linux image containing `/bin/echo` and declaring no volumes.
The operator controls the CLI, Docker context and engine. Owner labels prevent
accidental cross-owner operations; they do not protect against a Docker
administrator or another caller with access to the engine.

`ProvisionDisposable` creates a container and runs one fixed task that emits
`callosum-disposable-ok`. It does not pull an image, grant privilege, mount host
data, publish ports, or accept a workspace or arbitrary command. The container
remains on the engine after the task exits. A new runtime using the same engine
and owner can `InspectDisposable` by full ID, without running the task again.
`RetireDisposable` rechecks identity and ownership and removes only that inactive
container, without forcing a stop or touching volumes, images, or other containers.

An uncertain dispatch is never retried or automatically cleaned up. Provision
returns the ID on later failure only if creation was verified; inspect that ID
to resolve its current state. If there is no verified ID, reconcile separately
as the engine operator rather than blindly provisioning again. There is no client
command, agent tool, workspace mapping, or storage migration.

Proof: `go test ./internal/runtime -run ^TestDisposable` exercises the runtime
against a synthetic subprocess engine that stores only test data in temporary
directories. It covers reconnection, exact-ID and owner checks, unsafe image
refusal, explicit retirement, and no retry after uncertain results. Live Docker
interoperability is not part of this proof.

---

## Home server (retired) (0071)

**Retired without acceptance.** Historical draft only. Its assumptions, decisions and rollout order are not requirements. See [Personal runtimes and Computers](README.md#personal-runtimes-and-computers) instead.

Two people each talk to their own assistants from a phone, a browser or a Mac. The assistants live on one always-on Linux machine. Closing the client never ends a reply. This replaces the shared Crumble server.

At `52b3228`, `callosum host serve` hosts the runs of one checkout. An assistant's main chat ([0058](0009-assistants.md#standalone-assistant-chats-0058)) has no hosted endpoint and ends with the client that started it. Recurring checks need a separate foreground owner per checkout ([0038](0009-assistants.md#recurring-responsibilities-0038)). The browser adapter only accepts loopback, one shared token and a conversation ID typed by hand.

### Multi-user means one instance per person

Each person has a Linux user, a `CALLOSUM_HOME`, model credentials and one Callosum service. Nothing is shared, and Callosum has no accounts or roles.

Agents run native commands as their OS user ([ADR 0011](../adr/0011-trusted-agents.md)). Accounts inside one shared runtime would not keep one person's agent away from the other person's files, so the separation has to be the operating system's. A shared assistant could later live in an instance of its own.

### Behavior

- **One service per person.** `callosum serve` owns that person's assistants: main chats, the project work they start, reports back, and recurring checks in every checkout. It runs in the foreground; systemd starts it at boot and restarts it. Nothing starts it implicitly, and local use without it stays unchanged.
- **Chats outlive clients.** A client starts a turn with a request ID and follows it by cursor, as in [0016](#local-hosted-connectivity-0016). Disconnecting changes nothing. A resend starts nothing new. After a restart, an unfinished turn shows as interrupted and is not repeated.
- **One owner per data directory.** While the service runs, the CLI on that machine sends chat turns through it. A second service for the same directory is refused.
- **Web client.** A page that works on a phone lists the person's assistants with avatar and state, opens the main chat, streams the reply, sends files, stops a turn and shows reports that arrived meanwhile.
- **Devices, not passwords.** On the server, `callosum device add NAME` prints a link and code that work once and expire after ten minutes. The device then holds its own credential. `device list` and `device remove` manage them; removal closes open streams immediately and leaves accepted work running. This reuses the registry of [0017](#remote-clients-0017).
- **Network.** The service listens on loopback only. The documented setup publishes it with HTTPS to the private network through `tailscale serve`, one port or name per person. Callosum does not depend on Tailscale, and being on the network is never enough to get in: every request needs a device credential.
- **Mac.** The desktop can add a server as a paired device and chat with its assistants beside local ones. Coding sessions on the Mac keep running in the Mac's own runtime.
- **Computers.** The runtime on the server is where an assistant lives; the computers it can act on are a separate choice. It always has the server itself. A Mac paired as a [Computer](0008-computers-and-workspaces.md#computers-0018) is meant to be a second one, limited to the directories its owner exposes and available only while it is awake and connected. Today that covers listing, reading and editing existing files, and assistants' chats cannot select a Computer yet. Until a slice below closes that gap, assistants on the server work only in checkouts on the server.

### Protection and its limits

Neither Linux user has `sudo`, membership in a container or VM group, or read access to the other's home. The service refuses to start as root or when its data directory is readable by others.

This does not contain an agent. It can still use the network, reach other devices at home, read whatever that Linux user can read, and use up the machine. A person who needs more isolation puts an instance in a VM; nothing in Callosum changes.

### Operation

The guide covers installing the binary, the two users, the systemd unit with restart and resource limits, model credentials in a file only that user can read, `tailscale serve`, updates and backups. A backup is a consistent copy of the whole data directory, taken nightly and before every update, because an older binary cannot open an upgraded database. Restoring one is part of the acceptance check.

### Non-goals

Sharing anything between people, accounts, roles, access from the public internet, moving assistants between machines, Discord and other messaging clients, and push notifications.

### Open decisions

1. **Her main client.** *Assumed:* a phone browser. If she mainly uses Discord, a Discord client moves ahead of the web client.
2. **Linux users or VMs.** *Recommended:* Linux users, if the mini PC holds nothing more sensitive than the assistants. If it also runs services or stores data that an agent must never touch, use one VM per person.

### Slices and acceptance

Use real processes, temporary data directories and a scripted provider.

1. **Hosted main chat.** Kill the client during a reply; a second client shows the complete reply. Resending the request makes no second model request. Kill the service during a reply; after the restart it shows as interrupted, and the next turn works.
2. **Service on the mini PC.** Both instances survive a reboot. Each Linux user is denied the other's data and gets no answer from the other's service without a device credential. A backup restores into a working instance.
3. **Web client.** From a phone: pair, chat, send a photo, lock the phone during a reply and return to the finished answer. A removed device is locked out at once.
4. **Mac client.** One conversation continues from phone to Mac and back.
5. **Mac as a Computer.** From the phone, an assistant on the server changes a file in an exposed checkout on the Mac and runs its tests there. With the Mac asleep it says so, and never uses another computer instead. This needs remote commands and Computer selection in assistant chats, specified in 0018 first.
6. **Switch over.** Import the Crumble bots ([0070](0009-assistants.md#assistant-files-0070)), use both side by side, then stop Crumble with a full backup kept. What else must be carried over, such as schedules, credentials and old chats, is decided before this slice.

---

## Managed hosting (0072)

**Proposed** · [Managed hosting decision](../adr/0013-managed-hosting.md)

An administrator provisions two personal runtimes on a Linux mini PC without hand-writing service definitions. Callosum reports which services are ready, stopped or failed and can issue a [client invitation](#client-onboarding-0073) for a selected runtime. The OS starts and supervises each service independently.

Provisioning is explicit. On cancellation or failure, report what was created, issue no invitation and never overwrite existing state. Stopping a service is not deleting its data. Administration does not require access to conversation content through the management interface.

At `52b3228`, the [host](#local-hosted-connectivity-0016) serves a checkout, not a person's entire assistant collection. Hosting main conversations independently of the client is a prerequisite for the [Mac experience](#multi-runtime-desktop-0074), not something service supervision solves.

**Check:** On a disposable Linux host, provision A and B, reboot, then stop A. B remains usable. Verify each service runs unprivileged, cannot read the other's private files or credentials, and rejects the other's client. Interrupt creation of a third service and verify A and B are unchanged.

**Model access:** Use the existing Soma service. After pairing, each person selects **Connect Soma** on their Mac and approves their runtime's device code in Soma using the existing OIDC sign-in. Soma handles identity and provider credentials. The personal runtime obtains and privately stores its own revocable Soma token so it can work while the Mac is offline. The endpoint may be shared; credentials never fall back to a server-wide token. This is separate from Callosum client pairing.

- **Same flow on every computer:** a Mac that runs its own agents connects with `callosum soma connect` or in Settings, without a host. A Mac used only as a client needs no connection and shows no warning. The app remembers the server address, never a credential, and suggests it for the next runtime. Each runtime still needs its own approval.
- **Limited access:** the runtime asks for a token limited to `inference`. It opens the approval page with the code filled in only when that link is exactly the server's own page for that code; otherwise the person types the code. A token with broader access, as older Soma versions issue, is revoked and never saved, and the previous connection stays. If the revocation is not confirmed, the person is told to do it in Soma.
- **Disconnecting** a runtime forgets its connection and revokes only its own token.
- **Older connections** without a scope keep working. Their status says that they have full access.

Axon (`b2a3713`, `docs/configuration.md`) and Crumble (`4b00d6f0`, `apps/docs/content/getting-started/providers.md`) document device sign-in. Callosum implements the same flow against the pinned Soma `d96eef20e169` (`pkg/server/oauth_device.go`).

- **Ownership:** the runtime requests the code, polls and stores the token in its data directory. Paired clients get the code, approval page, expiry, state and account name, never the token or device code. A sign-in outlives the client's connection. Cancelling it, revoking the device that began it or stopping the host ends it without saving anything.
- **Binding:** the token is sent only to the endpoint that issued it. Redirects are not followed, and an approval page on another host is refused.
- **Precedence:** a connection replaces the endpoint and token of the environment and settings files as a pair. Manual configuration applies only while there is no connection. A revoked or damaged connection is reported, never bypassed.
- **Model:** after connecting, a runtime follows the default model and effort of its Soma account. The person can choose others for one runtime, or return to the account default. Either applies to new work and to the next message in assistants' main chats, not to other saved conversations. While Soma does not provide the preferences, the last known ones of that connection apply. [0027](0002-configuration-and-models.md#configuration-and-model-selection-0027) has the full order.

**Check:** Cancel sign-in before approval and verify no connection is saved. Connect A and B to the same Soma endpoint as different users. Close both clients and restart both runtimes. Verify each can discover its own models. Revoke A's token in Soma: A must request reconnection, B must remain usable and both Macs must remain paired.

**Network:** Use the existing Tailscale network for the first deployment, without a Tailscale dependency in Callosum. Bind each runtime's client listener to the mini PC's Tailscale address on a distinct, stable port. Put the reachable endpoint in the invitation so users need no discovery or manual port entry. Clients connect directly with [pinned TLS and device authentication](#remote-clients-0017). Tailnet membership alone grants no runtime access.

**Check:** From a paired Mac on the tailnet, reconnect after a server reboot using the original endpoint. Verify an unpaired tailnet client is denied and neither listener accepts connections on the ordinary LAN address. If the Tailscale address is unavailable at boot, report the listener unavailable and retry without binding to all interfaces.

**Initial implementation:** [Linux provisioning](../managed-hosting.md) uses dedicated system accounts, private homes and hardened systemd units. The [two-runtime test](../../cmd/callosum/server_test.go) uses real host processes but substitutes account administration and service supervision. OS isolation and reboot still need verification on Linux. Device sign-in is implemented: [runtime checks](../../internal/runtime/soma_signin_test.go), [paired-client checks](../../internal/hosted/soma_connection_test.go) and [process checks](../../cmd/callosum/hosted_soma_test.go) use a loopback Soma. [Scope](../../internal/runtime/soma_scope_test.go), [account default](../../internal/runtime/soma_account_test.go) and [local command](../../cmd/callosum/soma_test.go) checks use the same fixture. A sign-in with a real Soma account through OIDC, against a Soma version with scopes, still needs a manual check.

Reverse proxy deployment is deferred; terminating TLS at a proxy would change the pinned trust boundary. No shared projects or central account service in this proposal.

---

## Client onboarding (0073)

**Proposed** · #13 · [Personal runtimes](../adr/0012-personal-runtimes.md)

The administrator gives each person an invitation for their own runtime over a trusted channel. On Mac, opening it identifies the destination and asks before connecting. The invitation supplies the direct endpoint, certificate fingerprint and a short-lived single-use secret. Never put secrets in request URLs or logs.

The Mac verifies the endpoint before sending the secret, enrolls as a named device and keeps its individual credential in Keychain. Cancel before redemption without enrolling. If redemption has an uncertain outcome, show how to inspect and revoke the device before issuing a fresh invitation. A client invitation never exposes this Mac as a Computer.

At `52b3228`, [remote clients](#remote-clients-0017) already have pinned transport and individual revocation (`internal/hosted/remote_test.go`). The invitation replaces manual transfer of a lasting credential, not ongoing authentication. No central login or gateway.

**Check:** Pair two Macs with separate invitations. Reject expired and replayed invitations. A mismatched certificate receives no secret. Revoke one Mac mid-reply: its stream closes, it cannot reconnect and the second Mac sees the completed reply.

**CLI:** [Operator commands](#remote-clients-0017) issue one opaque invitation for secure transfer. The host operator can replace a pending invitation or revoke an enrolled client and issue a new invitation under a fresh device name. See [process checks](../../cmd/callosum/device_test.go).

**Open:** whether an already paired client may invite additional devices.

---

## Multi-runtime desktop (0074)

**Proposed** · #13 · [Unified navigation](../adr/0015-unified-client.md)

After [pairing](#client-onboarding-0073), the existing sidebar shows assistants and projects from all connected runtimes. No global selection is required. Inspect an item to see its owner and, separately, where work is running. Distinguish ambiguous names at the point of selection. Choose the destination when creating an assistant.

At `52b3228`, `AppModel.swift` indexes main chats by assistant ID. Two runtimes may supply the same ID. Opening, sending, stopping and reconnecting must preserve both identities. This view does not copy projects or reconcile histories.

Show disconnected items without declaring their runs stopped. Keep local work usable. Reconnect to the owner and recover the outcome without resending the message. Closing the app does not stop hosted work; an explicit stop targets only the selected run.

**Check:** With a local and hosted runtime, use same-named assistants with matching IDs and different scripted replies. Start both, disconnect the host connection and stop the local run. Reconnect and verify the hosted reply appears once in the correct conversation. Repeat while quitting the Mac app during the hosted turn.

**First slice:** Mac pairing and main chats cover hosted text conversations alongside local ones. The host owns the reply after disconnect; reopening reads the saved conversation. [CLI process checks](../../cmd/callosum/hosted_assistant_test.go) and [host checks](../../internal/hosted/assistants_test.go) exercise disconnect, retry, stop and restart. This first slice did not cover settings or projects. Each host's [Soma connection](#managed-hosting-0072) and default model are set in Settings.

**Attachments:** [0069](0003-tools-and-integrations.md#message-attachments-0069) extends the first slice to files and images. On the Mac, attach an image and a document to a hosted assistant. After acceptance remove the originals and reopen the conversation. Verify both copies belong to that turn and are previewable without a local checkout. A refused upload must leave the message and attachments available for correction.

**Managing a paired assistant:** Select it by runtime and stable ID, not name. Create on an explicit destination. Changes to a profile use its saved revision; a conflict leaves the draft intact. Memory, integrations, projects and responsibilities belong to that runtime. See [management checks](../../internal/hosted/manage_test.go) and [two-host isolation](../../cmd/callosum/personal_hosts_test.go). A dropped connection after a change can leave its result unknown; refresh before retrying.

**Chat controls:** Select a model from the host, activate a host user skill, apply an avatar or read a project result linked from the chat. Never open the host’s workspace as a local path. The [menu bar](0011-clients.md#menu-bar-assistant-0068) can select a paired assistant independently of the foreground chat.

**Open:** how much hosted history to retain for offline viewing. Unconfirmed request IDs currently last only for the app session.

---

## Background services (0078)

**Proposed** · #14, #13 · builds on [Computer pairing](0008-computers-and-workspaces.md#paired-computers-0077) and [persistent checkout hosts](#local-hosted-connectivity-0016). At 5df5b80 `runtime serve` and `computer connect` both require a foreground terminal. Mac project conversations already follow a host when one is present (`AppModel+Hosted.swift`); closing a standalone app-owned process is not equivalent to leaving a host.

A user explicitly installs a Computer hub, a Computer connector, or a persistent checkout host. Each runs with that user's identity, independently of terminal windows. Use launchd LaunchAgents at macOS GUI login and systemd on Linux, not a supervising Callosum daemon. Keep legacy file-only invocations and daemon-free CLI usage unchanged. Linux managed personal runtimes already use systemd. The desktop Settings UI should expose local status and allow explicit changes. An install on one machine does not install on another.

Reuse existing keys and state. No credentials in service definitions. No network listener for a checkout host; a Computer hub needs an explicit address. A connector reconnects to its paired runtimes. Its installed environment must find Cua Driver if available. The OS still requires a logged-in GUI and its permissions. Status distinguishes service state from connectivity. Stop, restart and uninstall are explicit; uninstall leaves pairings, history and files intact. Reject collisions and unsafe arguments. Never replace a foreign job or silently adopt a running foreground process.

**Checks:** use temporary homes, stand-in service managers, valid native definitions and isolated processes. Test install/status/restart/removal, failure and cancellation, two pairing directories, host disconnect and reconnect without new work, and no secret capture. Manual: confirm start at login, including a real Tart guest; quit and reopen the desktop during a hosted checkout turn. Starting services on the operator's machine, backgrounding every checkout automatically, migrating running work, scheduling and a global login daemon are out of scope.

### Guided setup

An administrator can enable a hub on an explicit IP and port for an existing managed Linux account without editing systemd files, then create a Computer invitation. On a Mac the owner can paste that invitation into Settings, review the native access and enable sharing. A single terminal setup command is also available without the desktop app. Adding a runtime preserves previous pairings and workspace choices. Declining must not start a service. A consumed invitation and failed service installation must be distinguishable from a failed pairing. Include instructions for macOS Local Network access, a separate decision from Accessibility and Screen Recording. See the [integration plan](../plans/2026-12-23-computer-setup.md).

### Implementation and verification

- [Operator guide](../background-services.md): commands, login semantics, limitations and removal. Checkout supervision uses the existing per-checkout socket. The Mac app is not a permanent local client for standalone assistant turns.
- [Native lifecycle fixtures](../../internal/background/background_test.go): user service definitions, idempotent start/stop/removal, refusal of edited files, install failures, cancellation, argument quoting and environment boundaries.
- [Checkout owner test](../../cmd/callosum/runtime_service_test.go): start an isolated real host with a stand-in manager, observe it with independent clients, refuse a second owner, verify restart changes its instance identity and uninstall returns ownership to a foreground process.
- [Computer setup](../../internal/computercli/service_test.go) and [lifecycle routing](../../internal/computercli/lifecycle_test.go): preserve both pairing directories and canonical workspace locations, reject a missing identity and an in-use state directory, and report status separately from inventory.
- Settings tests: service selection, confirmations and errors with scripted commands. The connector is installed explicitly from its own machine. No implicit sharing when the app launches.

---

## Topology (0079)

**Accepted for implementation** · extends [background services](#background-services-0078), [multi-runtime desktop](#multi-runtime-desktop-0074) and [paired Computers](0008-computers-and-workspaces.md#paired-computers-0077). Connection state was spread over separate Personal Hosts and Background Services pages. A user with several machines cannot see at a glance what is connected to what.

**Settings → Connections** replaces the Personal Hosts and Background Services pages. A map on top chooses; the settings of what is chosen, and only those, appear below it. This Mac holds its checkout host, sharing and Computer hub; a host its Soma account and removal; a Computer its revocation. Pairing a host and adding a Computer start from the map. A host can be given a name, while pairing or later. It is a label on this Mac only: the app shows it wherever it showed the address, adds the address if two hosts share it, and still identifies the host by address. If the chosen node is gone, this Mac is chosen.

The map draws only runtimes and Computers: this Mac in the middle, runtimes on the left (each personal host, and the selected checkout's host once there is one) and the Computers paired with this Mac's hub on the right. This Mac is [both a runtime and a computer](../adr/0014-computer-roles.md): its own agents use its files and shell directly, and agents of other runtimes can use it only through its connector. Its node names both roles, and the sides are headed as *other* runtimes and *other* computers, each with what it is for. Each node says what it does, such as which assistants it runs or that agents can use its files, shell and desktop. Accounts, assistants and the hub are not nodes. A [Computer](../adr/0014-computer-roles.md) is never drawn as a runtime. If the hub does not answer, the heading above the Computers says so.

- The page needs no legend: a node that is not connected says so. Its line is dashed; a solid line means it answered the latest check. A running process alone never makes a line solid.
- A moving dot marks work the app follows across that connection, and the node names who is working. With Reduce Motion the line is emphasized instead. An assistant whose chat has not been opened since launch can work without being marked, so the page never calls one idle.
- With many nodes the rows move closer, and connected nodes then show only their name. If even that does not fit, the map scrolls and starts around this Mac.
- Local checks repeat every five seconds and network checks every fifteen, only while the page is open. A slow host is not asked again before it answers or times out.
- Opening the page and choosing on the map only read. Every change keeps the confirmation it had before, and a change in progress survives choosing something else or leaving.

The map is a projection of state the runtimes already report, so it adds no backend behavior. Not included: Computers paired with a personal host, which its API does not expose to clients; which Computer a run is using; the hubs this Mac is shared with, since the connector reports only its process; dragging or saving a layout.

**Checks:** with scripted commands, show an answering and an unreachable host, connected and disconnected Computers, and a running hub that does not answer. Show no accounts or assistants as nodes. Recover after a host returns. Mark work only while a followed reply runs. Prove that refreshing calls only read commands. Manual: light and dark appearance, narrow window, keyboard, VoiceOver and Reduce Motion.

Proof: topology tests.

---

## Background chats (0085)

Accepted direction: a chat is never a foreground process owned by its window. Use the existing running host. No startup wizard, fallback to in-process inference after an error, new daemon or service installation. Extend [hosted connectivity](#local-hosted-connectivity-0016) and [coding sessions](0010-projects-and-sessions.md#coding-sessions-0083) in line with [one owner](../adr/0003-execution-ownership.md).

A client can stop listening without cancelling work. Explicit Stop still targets one active run. Reopen or attach from a fresh client to see progress and the saved outcome. Starting in a new worktree must preserve settings and report the resulting checkout. A disconnected request never silently starts again. Keep paired clients' authority unchanged.

---

## Desktop runtime readiness (0086)

Accepted: when the desktop opens, ensure the local assistant host in the user's home directory is ready. Before local chat submission check the actual owning checkout, including provisioned worktrees. Reuse an answering host. A missing host may start in the background without installing a login service. Do not retry a prompt, start remote machines, change a paired target, or fall back to app-owned inference. A failed launch must explain that nothing was sent. This updates [0085](#background-chats-0085) for the Mac app only.

Check: open with a missing socket, request readiness twice, verify the same host answers after the client exits, and verify that an ordinary CLI prompt still requires a host.

### Runtime updates

At `e04c396` reopening the desktop can reconnect to a host still running a previous executable. A local socket host checks its own installed executable for replacement and restarts in place when idle. Close admission atomically with the idle check. A delegated session, job or accepted request must finish normally. Show **Update pending** until the host can restart. Connections lists local runtimes and identifies older paired hosts by release version. A missing version is unknown. The client never supplies an executable, terminates a PID or restarts a paired host. No preference or new service.

[Host tests](../../internal/hosted/update_test.go) cover job ownership and closing admission. [Assistant tests](../../internal/hosted/assistants_test.go) keep delegated work active after the parent ends. The [process test](../../cmd/callosum/runtime_update_test.go) replaces an executable during a job, verifies the new instance and reads the job's saved output. [Desktop tests](../../apps/desktop/runtime_updates_test.go) cover the pending indicator and paired version comparisons.

---

## Proposed · Public Go client

**Status** · Proposed and implemented, pending review and integration. No issue tracks it yet. Extends [local hosted connectivity](#local-hosted-connectivity-0016).

**Outcome.** A Go program outside this module, such as a terminal UI, directs local Callosum work through an importable package instead of running commands or its own model loop. The host stays the [only owner](../adr/0003-execution-ownership.md).

### Behavior

- Find a workspace's host by the default socket, or list the answering hosts. Check that it is durable and serves the expected workspace before use. A missing host is an error for `Open`.
- Start or continue a conversation under a caller's request ID, without automatic retries. A resend reports the existing run.
- Stream text, tool and steering progress. Reconnect after the last cursor, or adopt a snapshot. Detaching never cancels.
- Steer, cancel, list active runs, and list, read and continue saved conversations. A worktree conversation leads to the host that owns it.

### Decisions

1. **Same transport, not a second client.** `internal/hosted/transport` holds the socket calls and the reconnect logic. The internal client adds calls with runtime types; the public package adds discovery and saved work. A caller links neither the runtime nor SQLite.
2. **Contract types are aliases** of `internal/hosted/wire`. Copies would need conversion and drift with each new field. The cost: a wire change is a public change, and `go doc` shows aliases, so the [guide](../go-client.md) describes their use. Saved-work views are the exception, because their originals are runtime types.

### Host launch, questions, tool recovery and history pages

- **Launch on request.** A caller can ask for the workspace's host to be started when none answers, naming the executable. An answering host is always reused. Concurrent launchers end on one host, because the socket lock elects it. The host outlives its launcher, and no client call stops it. Nothing is sent before the host answers as the right one. A failed launch reports what the host printed. The host's environment holds no variables beyond the basics unless the caller passes them.
- **Questions.** An ordinary local start can opt in to `ask_user`, which until now only assistant chats offered ([ADR 0017](../adr/0017-ask-user-routing.md)). Side questions, follow-ups, ephemeral runs, project agent turns and paired clients cannot. A client reads waiting questions and answers one once. A question ends with its run and does not survive the host.
- **Models.** A client reads the host's model catalog, with each upstream's failure beside the models that could be listed.
- **Tool recovery.** Work history, not the event window, is the source for missed tool operations. A client reads them in bounded pages in the order they started, and merges live events by operation ID. An operation never goes back from finished. The host saves a finish just after it reports it, so a page also reflects the finishes it reported most recently.
- **History pages.** A client lists the conversations of exactly one workspace, most recently active first, in pages without an overall limit. The existing list of 100 across workspaces stays.

Launch, tool pages and history pages are for the private socket only.

### Terminal parity

A terminal that ran its own agent loop needs more than metadata. These calls are for the private socket only; paired clients are refused.

- **Saved work.** Turns are read newest page first, with reply text, calls, arguments and result previews. One call reads a whole saved result. Runs started without `Retain` have no such content and say so.
- **Live detail.** `Detail` on an ordinary start adds reasoning text and the unredacted arguments and results of tools. Snapshots never repeat them.
- **Read-only turns.** `ReadOnly` offers and dispatches only `list`, `read`, `find` and `grep`, without delegation or MCP.
- **Queue.** A client queues, reads, edits, discards and releases messages. Each keeps its own model, effort, skills, attachments, MCP servers and modes until it runs. The same request ID with other settings is a conflict.
- **Subagents.** A client lists a conversation's subagents and stops one with its descendants. The parent continues.
- **Context and handoff.** A client reads what the next turn resends, in bytes by kind, and the deterministic handoff record.
- **MCP.** A start names registered servers. A changed or missing definition refuses it.
- **Jobs.** Listing with `detail=true` adds the command and times. Status and plain listings still omit them.
- **Background commands.** `Background` lets the agent start commands that run beside it and report their end; see [0006](0006-automation-and-jobs.md#agent-background-commands).

Still missing: side questions when no run is active, compaction in place, multi-select answers, and moving a conversation to another directory. Callosum has no web tools of its own; attach an MCP server for search.

### Recovery limits

Recovery restores each operation and its latest state, not each missed event. Periodic `running` events and activity previews are gone. A finish older than the host's recent ones lacks `truncated`, the MCP fields and the changed path of a remote edit, which history does not store. An operation without a saved result in a run that ended is `unsettled`: it may have taken effect. A conversation that becomes active while a client pages moves to the front, so the client sees it by listing again.

### Non-goals

Stopping or supervising a host, paired network clients, assistants, and migrating Axon.

### Acceptance

- [x] Detach during a tool run, resend the start and resume from another connection: only the missing events arrive, with one run and no extra model request.
- [x] Break the connection past the replay window: a snapshot restores the exact text.
- [x] Resend steering: it is recorded once and delivered. Only an explicit cancel ends the run.
- [x] Restart the host: the saved run, list and transcript are readable, a resend is a duplicate, and the conversation continues.
- [x] Discover two hosts, find the owner of a worktree conversation, and refuse the wrong host.
- [x] Build and run a separate module against a real host, and check that it links no runtime package.
- [x] Three launchers at once end on one host in its own session, which outlives them and is reused. A failed launch reports the host's message and leaks no variable. An answering host of another kind prevents a launch.
- [x] A run that opted in asks, and one answer of several counts. Other runs are not offered the tool. Side questions and paired clients are refused. A question ends with its run.
- [x] Models are listed beside an upstream that failed, without a model request.
- [x] Miss tool events outside the window, resume from saved state and restart the host: each operation appears once, finished. A finish that is not saved yet is included. An operation of a dead run is unsettled.
- [x] Page through 105 conversations of one workspace while the oldest becomes active: none repeats, and another workspace's is absent.

- [x] Read a turn's calls and a truncated result, then the whole result, also after a host restart. Snapshots hold no live detail.
- [x] A read-only turn that still calls `shell` changes nothing.
- [x] A queued message runs with its own settings after an edit. A discarded one cannot be edited.
- [x] Stop one subagent: its parent completes, and a second stop is refused.
- [x] A paired client can neither start with these options nor reach these routes.

Proof: [terminal parity](../../internal/hosted/public_terminal_test.go), [public client](../../internal/hosted/public_client_test.go), [launch](../../internal/hosted/public_launch_test.go), [questions and models](../../internal/hosted/public_questions_test.go), [tools](../../internal/hosted/public_tools_test.go), [merge order](../../client/tools_test.go), [history](../../internal/hosted/public_history_test.go), [external caller](../../examples/external-client/main.go).

---

## Web interface

**Accepted** · 1 January 2027 · first slice of M9 (#20) · [plan](../plans/2027-01-01-web-backend.md)

**Outcome.** Open the web interface, see the host's real conversations and read one, including a reply that is still being written. This slice only reads.

### Behavior

- `callosum web` adds `GET /api/threads`, `GET /api/threads/{id}` and `GET /api/runs/{id}/events` to its loopback API. The existing address, origin and token checks apply. Local attachment paths are removed.
- The event stream is newline-delimited JSON with the host's frames and cursors. It always starts with a snapshot, also after a reconnect, because a cursor from before a host restart is not reliable.
- Chats are grouped by project. A chat from a checkout that no longer exists belongs to the project recorded for that checkout. Without a record it has no project and is listed under Chats.
- Closing the page ends observation and never cancels work. Reconnecting starts nothing.
- A run that is live in another process cannot be streamed. The page reads the saved conversation repeatedly instead.
- When the host is unreachable, the page keeps showing what it last read and says so. It keeps trying to reconnect.
- A failed run without a recorded reason says that no reason was saved.

### Limits

The list holds the newest 100 conversations. Diffs, command text and the position of steered messages are not available. The page shows changed paths and counts per tool.

### Acceptance

Go tests cover each route, a wrong token and origin, a stream that outlives the server's ordinary timeouts, and a client that leaves. The browser checks cover reading, streaming, losing the host and reloading during a reply.
