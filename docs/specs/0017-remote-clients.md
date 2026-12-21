# 0017 — Remote clients

**Status:** Proposed, with the [decisions](#decisions) below recorded. Transport and [operator access](#operator-access) are implemented on the M4.1 host; the OpenAPI contract and full acceptance are [still needed](#integration-still-needed). · **Issue:** [#13](https://github.com/cheetahbyte/project-callosum/issues/13) · **Milestone:** M4.2

From a second machine, start, observe, steer and stop a durable run hosted by a running Callosum runtime, while a local client watches the same run. A client can drop the connection, reconnect and catch up without duplicating work or silently missing outcomes. Builds on M4.1 hosted runs (a private Unix socket, specified separately). See the [roadmap](../roadmap.md), [execution ownership](../adr/0003-execution-ownership.md), [run lifecycle](../adr/0006-run-lifecycle.md), [trusted agents](../adr/0011-trusted-agents.md) and [Communication and synchronization](../../README.md#communication-and-synchronization).

## Relationship to M4.1

This spec adds an authenticated network transport to the runtime that M4.1 delivers. It depends only on M4.1 providing one owning runtime per hosted run and an application interface for commands, queries and live activity. It does not specify how that runtime is started, supervised, locked or structured. Where M4.1 already defines a command's validation, lifecycle or idempotency over the socket, the network transport inherits it unchanged. The transports differ in authentication and receipt attribution, not in which shared work an authorized client can address. If M4.1 lands different semantics, revise this spec before acceptance rather than building a second set. In particular, events, cursors, snapshots and replay are M4.1's: this spec adds no second event model.

## Contract

- **Opt-in listener.** The runtime accepts network clients only when the user configures a listen address. Plaintext HTTP is allowed only on loopback, the same rule as `SOMA_URL`. A non-loopback address needs TLS, or the runtime refuses to start the listener and reports why. The socket and embedded use continue to work without a listener.
- **No external services.** No Callosum account, relay, hosted identity provider, certificate authority or telemetry. The user supplies reachability between machines, for example a VPN or an SSH tunnel. Callosum does not depend on either.
- **Pinned transport.** The runtime serves standard TLS 1.3 with a self-signed certificate that it creates once and keeps across restarts. Users may supply their own certificate and key instead. A client accepts exactly the certificate whose SHA-256 fingerprint it was enrolled with. There is no trust on first use: a client without a fingerprint cannot connect, and never learns one from the connection. If the certificate does not match, the handshake fails and the client sends nothing of the request, the `Authorization` header included. A client does not send its secret over plaintext, through a proxy or to a redirect target. Replacing the certificate means enrolling every client again.
- **Paired clients.** On the runtime's machine, under its OS user, the user creates a named client credential. Callosum shows the enrollment once: the client name, the secret and the certificate fingerprint. The user carries it to the client over a channel they already trust. Callosum stores only a verifier and the name. Users can list credentials and revoke them individually. A name is never reused, even after revocation, so that an actor in history stays unambiguous. A client sends its secret in the `Authorization` header for HTTP requests and for the WebSocket upgrade, never in a URL. A missing, unknown or revoked credential, or a secret in a URL, is refused with no command accepted. Credentials are individual: there are no shared secrets, roles or accounts.
- **One interface, one owner.** HTTP with JSON carries commands and queries. A WebSocket carries live subscriptions. Both are described by machine-readable contracts (OpenAPI and typed message schemas, per the [engineering guide](../engineering.md)). Every request reaches the owning runtime, which applies the same validation, authorization and lifecycle rules as for socket and embedded clients. Clients never open the store, never own a run and never take one over. Disconnecting a client never cancels work.
- **Commands.** Commands start a prompt or continuation, ask, steer and stop. Each needs a request ID. Acceptance and its deduplication record commit together. A remote client's request IDs are scoped to its paired credential. Work history displays them as `client:NAME/CREDENTIAL_ID/ID`. Resending the same command under the same ID from the same client returns the original receipt and the run's current state, and sends nothing, also across reconnects and host restarts. Reusing the ID with different input is refused. A receipt lookup by request ID cannot adopt or reveal another credential's command or a socket command, even when a socket ID resembles an attributed remote ID. Concurrent duplicates yield one acceptance. State-dependent actions carry an expected revision and report a stale conflict. This doesn't apply to ordinary messages, and steering keeps its own ordering rules from [0013](0013-follow-ups-and-steering.md). Deduplication does not make external effects exactly-once.
- **Authority.** A live credential carries the authority of the runtime's OS user, the same as a socket client. Agents are [trusted by default](../adr/0011-trusted-agents.md): there are no permission tiers or tool ceilings, and a remote run gets the same tools as a local one. Paired clients share the same runtime: any can list active runs, query and observe a named run, steer or cancel it, or continue a named conversation, subject to normal runtime lifecycle and residency rules. Request ID scoping is not run visibility or write authorization, a sandbox, or an agent trust level. The credential decides who may connect, not what an accepted run may do; protect it like an SSH key. Accepted remote commands include `client:NAME` in their attributed receipt keys. The displayed request ID is not a proof of provenance. Revocation, refusals of revoked credentials and pairing are recorded with the actor, never with secret values.
- **Selective subscriptions.** On one socket, a client subscribes to runs it names or to the runtime's run list, and can unsubscribe. It receives nothing else. Every event carries a cursor, as in M4.1. The typed messages are in [`internal/hosted/wire`](../../internal/hosted/wire/remote.go).
- **Cursor reconnect.** Replay follows M4.1: the runtime keeps a bounded window of each run's events in memory, streamed reply text included. To resubscribe, the client sends its last applied cursor. The runtime sends the events after it exactly once, in order, then live events. If it cannot replay from that cursor, it sends an explicit `reset` instead, with a fresh snapshot bound to a cursor and then the events after it. A snapshot replaces what the client knows about the run, accumulated text included. Reasons include a cursor outside the retained window, a cursor from another runtime, or a changed filter. A runtime restart always resets: cursors do not survive it. Taking the snapshot and handing off to live events is atomic: an event committed in the meantime is neither lost nor duplicated. A reset says that intermediate notifications were not recovered.
- **Slow consumers.** Each connection has a bounded output queue, filled by subscriptions that pull from each run's log. A subscription whose queue is full when the run's retained window moves past what it still has to send disconnects the client as `overloaded`; it then recovers by cursor or reset. A write that stays blocked past the host's write timeout drops the connection without a reason. A slow client never blocks, slows or drops work for the run or other clients.
- **Liveness.** The runtime pings each subscription socket with a bounded timeout and drops one that does not answer (`heartbeat_timeout`). Client reconnects use bounded, jittered backoff. A client shows `disconnected`, not a run state. A lost connection proves neither termination nor permission to act.
- **Revocation.** Revocation commits before it returns. After that, the runtime rejects requests with that credential and accepts no command from it, including commands already received but not yet accepted. It closes that credential's open sockets with a `revoked` reason and discards their queued output. Commands accepted before revocation, and their runs, are not cancelled; stopping them is a separate command. A command whose acceptance is in progress when revocation starts is accepted, and revocation returns after it. Other clients are unaffected.

## Progress and failure

Clients see connection state, subscription resets with reasons, run lifecycle including `stopping` and `stopped`, operations with `effect=unknown` where applicable, and refusal codes. The codes are M4.1's, plus `unauthenticated` and `revoked` for requests, and the close reasons `revoked`, `overloaded`, `heartbeat_timeout` and `shutting_down` for subscription sockets. If the runtime dies, every client reports `disconnected`. Recovery follows [0010](0010-recovery.md) when an owner next starts. A client never infers an outcome and never resubmits automatically.

## Acceptance cases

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

## Non-goals

These are out of scope: browser and messaging clients and CORS (M9), multiple users or roles, offline mutation queues, synchronization between runtimes, the remote computer protocol (M5), file streaming, relays or public-internet hardening, remote ephemeral runs, replay that survives a runtime restart, permission tiers or tool ceilings per credential, certificate rotation without enrolling clients again, and push notifications.

## Decisions

1. **TLS without a CA.** Standard Go TLS with a self-signed certificate, identified by the SHA-256 of the certificate. The fingerprint reaches the client in the enrollment, out of band; there is no trust on first use. No cryptography of our own. Plaintext stays limited to loopback, because a mistyped address would otherwise send the bearer secret in clear.
2. **No remote grant ceiling.** An earlier draft gave each credential a tool ceiling. [ADR 0011](../adr/0011-trusted-agents.md) removed client-selected grants: a client chooses no trust level, and a ceiling would turn an ordinary remote prompt into text-only work. A stolen credential is therefore as powerful as the runtime's user; pinned TLS, individual credentials and immediate revocation are the protection.
3. **Cursor source.** In memory, as M4.1 does, with streamed text in the retained window, and a reset after a restart. Deriving cursors from committed history would survive a restart but would be a second event model beside M4.1's. Revisit if resets after restart prove costly.
4. **Request ID scope.** The host and work history use the same receipt key for remote starts and steering: a reserved U+001F marker followed by `client:NAME/CREDENTIAL_ID/ID`. Raw request IDs reject control characters; socket and embedded IDs remain unchanged. The marker is not shown in history output. No schema migration is needed. Old `client:NAME/ID` records are ambiguous with local IDs; they remain readable and are not matched by new remote retries. Resending a preview-era remote request can therefore start new work. Explicit access to a run by run ID is separate from looking up a receipt by request ID.
5. **Revocation and accepted work.** Revocation rejects new work and closes streams. Accepted work is not cancelled, because access and lifecycle are separate decisions; a user who wants the work gone stops it.

## Implemented so far

- [`internal/remote`](../../internal/remote/remote.go): the listener rule, the stable self-signed certificate and its fingerprint; pairing with a secret shown once, a stored verifier, listing and a registry that survives a restart; a client that sends nothing to a server with another certificate, over plaintext or to a redirect target, and cannot be built without a fingerprint; refusal of missing, malformed, unknown and revoked credentials and of secrets in a URL; revocation ordered against acceptance.
- `hosted.Host.ServeRemote` serves the host's routes and `GET /v1/subscribe` (WebSocket) to paired clients on a listener the caller supplies. The host opens no network listener by itself. Commands are accepted under the registry; start and steering receipt keys are scoped to the paired credential without restricting access to shared runs.
- `client.NewRemote` and `Client.Subscribe`: the typed client over pinned TLS, with the socket client's methods and reconnecting `Follow` (jittered backoff), and the subscription socket.
- [Acceptance tests](../../internal/hosted/remote_test.go) run in one process over loopback TLS against a real host, registry and certificate, with a gated run function and, for restarts, a durable runtime with a scripted Soma.

## Operator access

`callosum host serve` remains socket-only. To serve both the socket and pinned TLS, explicitly pass a bind address on each start. Start on loopback unless you intend to expose the host on another interface:

```sh
callosum host serve --listen 127.0.0.1:8443
```

In another terminal on the host machine, in the same checkout (or using the same `--socket PATH`):

```sh
(umask 077; callosum host pair browser > browser-enrollment.json)
callosum host list
callosum host revoke browser
```

Use a new private enrollment file, outside the checkout. `pair` returns JSON with `name`, `token` and `fingerprint` exactly once. Transfer it securely to the client with the `https://` endpoint reported by the host. Do not copy the token into arguments, URLs or logs. If enrollment output is lost, list and revoke the credential, then pair under a fresh name. The remote connection never offers administration, even to a paired client. Revocation ends that client's streams without stopping accepted work or affecting another client.

The host keeps `<socket>.tls.crt`, `<socket>.tls.key` and, on first pairing, `<socket>.clients.json` in the private socket directory. Use the same socket path to keep pins and revocations across restarts. To supply an existing certificate and key instead, give `--tls-cert /absolute/cert.pem --tls-key /absolute/key.pem` with `--listen`. Replacing the cert invalidates existing pins. Both transports stop with the foreground owner. Neither deployment configuration nor workspace files start a listener automatically. Treat paired clients as having your OS user's authority.

[D-access tests](../../internal/hosted/access_test.go) verify optional loopback TLS beside the socket, socket-only administration, live individual revocation, and stable pins and revocations across restart. [CLI tests](../../cmd/callosum/hosted_access_test.go) exercise the local commands separately.

## Integration still needed

- browser and messaging enrollment consumers (separate increments under [0040](0040-personal-workflows.md));
- recording pairing, revocation and refusals of revoked credentials in work history (accepted commands are attributed through their request ID);
- the OpenAPI contract and generated message schemas; the Go types in `internal/hosted/wire` are authoritative until then;
- automatic resubscription with backoff for the subscription socket, and a client-side heartbeat;
- the acceptance cases with real processes, and the remaining cases (expected revisions, asking, remote stop as `stopping` then `stopped`, kill and recovery).

## Evidence

Lessons from earlier projects. The source was reviewed but not run, and the Axon and Crumble citations were spot-checked.

- Hand the snapshot off to live events under one lock: axon@b2a3713 `internal/rpc/hub.go` (`Hub.handleJoin`, `TestHubLateJoinAndTakeover`). A fix for live notes being lost during a history load: cortex-ng@735c842 `9bc9f91`, `internal/app/live_unit_test.go`.
- A snapshot restores state, not missed notifications: crumble@4b00d6f0 `apps/server/src/contract/api-contract.ts` (event streams without replay). cortex-ng-chat@33664b1 `internal/crumble/stream_test.go` (`TestChatStreamReconnectsWithoutRefetching`).
- Test reconnect timers at their real defaults: cortex-ng-chat `9c2ddea` fixed a 45 s idle limit that behaved as 8.1 s.
- A retry reuses the logical command, and changed content under the same ID is refused: crumble `apps/server/src/bots/bots-submissions.ts` (`send`). cortex-ng-chat `internal/crumble/client_test.go` (`TestSendRetriesWithSameRequestID`).
- Serialize dispatch, and don't let a duplicate answer consume the next question: axon `internal/rpc/questions_test.go` (`TestQuestionLostAcknowledgmentReplayLeavesLaterQuestionOpen`).
- Use bounded per-peer queues and drop the peer, not the runtime: axon `internal/rpc/transport.go` (`outputQueue.send`, `TestTransportOverflowCountsInFlightAndStopsWriting`).
- Revocation that only rejects later requests leaves open streams live: crumble `apps/server/src/app/multi-user.test.ts` tests HTTP rejection after logout, not stream closure.