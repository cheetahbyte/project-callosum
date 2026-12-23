# Delegated Soma enrollment implementation plan

**In progress · #21.** [Behavior and acceptance](../specs/0080-soma-enrollment.md) · [ADR and wire contract](../adr/0016-soma-enrollment.md) · [Soma evidence](../research/soma-enrollment.md)

**Goal:** one interactive login, independent inference access per personal Runtime. Extend device grants, not pairing privileges. Keep Soma authoritative and approval secrets outside agent reach. No new daemon, replication, general delegation framework or migration of existing tokens.

**Release gates:** prove direct TLS reachability, protected signing on each supported platform and Mac isolation against an actual agent shell. Disable delegated mode where these fail. Use standard Go TLS and platform key APIs; do not build a signing daemon. Protocol constants below are proposals, not existing APIs.

## Tasks

1 → 2 → 3 → 4. Task 5 is separate follow-up [#22](https://github.com/cheetahbyte/project-callosum/issues/22). Work serially across shared contracts. For each automated scenario add a failing behavioral test, run the listed command, implement, rerun green. Use local fixtures, no paid prompts.

### 1. Register and revoke an authority (Soma, no blockers)

Consumes browser approval `pkg/server/oauth_device.go:216` and device state in `pkg/server/oauth.go`. Produces ADR steps 1–4, registration endpoints and `enroll` role.

- [x] Test §1 and §5 in `pkg/server/oauth_test.go` and `account_test.go`: explicit consent only, wrong key and replayed completion denied, no mint via ordinary token routes, no inference or account management with authority. Run `go test -race ./pkg/server`.
- [x] Add optional direct TLS listener in `cmd/soma/serve.go`, extend `pkg/server/oauth.go`, device handler/template, `tokens.go`, `multi.go` and dashboard. Persist public registrations separately from bearer lookup. Reject spoofed certificate headers, cross-mode exchange and session resumption. Show key, role and revocation. Test restart, legacy login, rollback and revoked authority rejection. Document in `docs/server.md`.

Verified locally in Soma: `GOFLAGS=-mod=readonly go test -race ./pkg/server`, dedicated CLI TLS race tests and `GOFLAGS=-mod=readonly ./scripts/check.sh` passed. Workspace mode requires overriding the local `-mod=mod` default. Deployment and platform key custody remain unverified.

### 2. Approve and use one grant (Soma, blocked by 1)

Consumes 1. Produces ADR steps 5–7, `POST /oauth/enroll`, `inference` role and identity-specific TLS client.

- [x] Test §§3–5 through real HTTP with two users and concurrent approvals/completions/revokes. Include browser bypass, blank scope, copied certificate without key, revoked identity on a reused connection, alternate bearer entry, restart, expiry and legacy inference. Run `go test -race ./pkg/server ./pkg/client`.
- [x] Extend same handlers and store; record lineage in Connected Apps. Bind optional absolute expiry to the immutable grant and require authority confirmation of the exact value (Unix seconds, zero for durable). Reject overlong policy or expired requests at approval and completion. Never log codes, proofs or approval URLs.
- [x] Allow a dedicated TLS client without API key in `pkg/client/client.go`. Ensure no authentication header is sent. Verify actual model listing, stream, upload, abort and endrun with local provider.
- [x] Publish compatible Soma revision before updating Callosum. Pushed [4ec9d5b](https://github.com/cheetahbyte/soma/commit/4ec9d5b30bf14ed7f23f252d54201801b3f4d6bd) on `feat/delegated-enrollment`. [Soma PR #9](https://github.com/cheetahbyte/soma/pull/9) merged; Callosum now pins merge commit `212b046bc9e6`.

Verified locally: `client.NewTLS` and the local provider lifecycle, concurrent grants and per-request authorization passed `GOFLAGS=-mod=readonly go test -race ./pkg/server ./pkg/client` and `GOFLAGS=-mod=readonly ./scripts/check.sh`. Timed inference registrations are capped at 24 hours; zero means durable.

### 3. Connect one headless Runtime (Callosum, blocked by 2)

Consumes 2. Produces owner-only hosted start result `{approval_id,thumbprint,expires_at,credential_expires_at}` plus existing status/cancel semantics.

- [x] Test §§2,5,6 directly in `internal/runtime/soma_signin_test.go`, `soma_scope_test.go` and `internal/hosted/soma_connection_test.go`. Run `go test -race ./internal/runtime ./internal/inference ./internal/hosted/...`.
- [x] Pin Soma in `go.mod`; extend `internal/inference/signin.go:80`, `run.go:116`, catalog and account requests, `internal/runtime/soma_connection.go` and `soma_signin.go:164`. Keep existing pending/slow-down logic. Persist only public registration metadata and protected key reference with strict old-reader rejection; do not combine manual token overrides with stored keys.
- [x] Extend `internal/hosted/{wire/,client/,}soma.go` alongside `handleSomaSignIn` and `enrollment.go:14` plus `internal/remote` invitation encoding for optional committed key. Require authenticated owner, pinned identity and matching attempt; no secrets in status. Verify old invitation decoding and unsupported-server fallback before offering approval.

Verified locally: invitation → approval → TLS inference and restart with a real Soma server and fixture upstream. Full Go build, tests, race tests, vet and lint passed. No live model or platform custody checks.

### 4. Mac consent (Callosum, blocked by 3)

Consumes 1 and 3. Produces §1–2 UX; security decisions stay in Go/Soma except platform-protected consent and signing.

- [x] Exercise skip, explicit approval, account mismatch, cancellation and old peers in `apps/desktop/Tests/CallosumDesktopUITests/PersonalHostModelTests.swift` and `cmd/callosum/hosted_soma_test.go`. Run `swift test --package-path apps/desktop` and `go test ./cmd/callosum`.
- [x] Extend `cmd/callosum/hosted_soma.go` for public flow data only and `PersonalHosts.swift:247` after redemption. Add protected bootstrap and approval in the signed app, not the CLI or shell-launchable helper. Verify account and host independently of editable labels.
- [ ] Manual §§1,2,5: perform fresh OIDC setup, inspect shell-accessible files, logs, IPC, browser automation and signing access from a real agent. Confirm one login, mandatory local presence and no approval from shell alone.

Automated checks passed: Swift package tests, Go CLI build, full Go tests and race tests, vet and lint. Bootstrap builds the consent page from the trusted browser base and Soma’s user code. The signed bundle, Secure Enclave custody, real browser consent and shell isolation remain unverified.

### 5. Provision without Mac (deferred to #22, outside #21)

Consumes 1–3. Produces §§3–4 unattended lifecycle.

- [ ] Test `cmd/callosum/server_test.go` with real host processes and two OS identities where supported. Run `go test -race ./cmd/callosum`.
- [ ] Extend `cmd/callosum/server.go` and `docs/managed-hosting.md`. Only protected provisioning may reserve a one-use job (ID, account, issuer, pinned host, committed key, deadline, credential expiry). Bind to launch output through trusted supervisor, atomically claim before approval, persist attempt ID, reconcile uncertain results, never auto-retry a consumed job. No wildcard approval listener. Revoke on teardown.
- [ ] Manual §§3–6: run Linux isolation and reboot checks with Mac offline, revoke in both orders, test rollback with old clients and Soma. Record redacted evidence in `docs/evidence/` and update spec, README and managed-hosting instructions before enabling. Run full Callosum integration checks per AGENTS.md.

## Deviations

- Task 3: new `soma_enroll_test.go` files in `internal/runtime` and `internal/hosted` exercise the direct path. A two-account test reproduced a wrong-account install: possession of the approval ID and thumbprint lets a different authority approve. Require `SomaDelegation.Account` from trusted setup alongside issuer and protected keys. A mismatch now triggers discard and self-revocation before installation; on failed cleanup check Connected Apps. Clients must not take account or issuer from the enrolling host.
- Task 3: the `SomaKeys` interface is injected, with in-memory custody for tests only. No production key backend is installed. Keep the feature off unless protected storage and signer isolation are demonstrated in tasks 4–5.
