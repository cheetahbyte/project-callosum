# Soma account access on this Mac and paired hosts (#13)

**Goal:** enter a Soma endpoint once, explicitly approve each inference runtime and inherit account preferences unless overridden. **Source:** [0072](../specs/0072-managed-hosting.md), ADRs 0001 and 0012 and Soma's device API in its current docs/server.md.

## Decisions and constraints

Soma holds identity. Retain the existing CLI transport and Go runtime for all provider operations. A bare client needs no account. No proxying, copied credentials, implicit authorizations, live inference, migration of legacy tokens or change to Soma itself. Preserve manual config and existing connections. Never expose token/device secrets in output, process arguments, logs or paired client state. Remember only a nonsecret URL as an onboarding suggestion. Keep local CLI operation independent of a daemon. Follow AGENTS.md.

## Tasks and acceptance

One Opus implementer owns these dependent tasks in order using TDD. Coordinator runs full checks. No commits. Preserve preexisting README, mise and website edits.

1. Scoped authorization (independent). Files: internal/inference/signin.go, internal/runtime/soma_signin.go and related tests. Interface: request scope=inference at /oauth/device, validate same-origin verification_uri_complete with manual code fallback. Require token response scope=inference. Never save a broader grant; best-effort revoke via its token_id and tell the user to revoke manually on failure. Keep old working connection intact on refusal. Test direct non-CLI with fake Soma for denial, cancellation, stale grants and older unscoped responses. Run `go test ./internal/inference ./internal/runtime -run Soma`.
2. Local and hosted connections (after 1). Files: internal/runtime, internal/hosted and cmd/callosum Soma code and tests. Expose status, sign-in, cancel, reconnect, disconnect, model selection. Read GET /v1/preferences (upstream, model, reasoningEffort). Keep explicit model/effort choices above valid account defaults. Don't block unrelated hosts on unavailable preferences. Test persistence, account change, revocation and host isolation. Run `go test -race ./internal/runtime ./internal/hosted ./cmd/callosum -run Soma`.
3. Native Settings (after 2). Files: apps/desktop HostSoma.swift, HostSomaRows.swift, SettingsView.swift, Kit, tests and docs. Replace environment-only setup with shared runtime controls. Explicit approval per runtime. No global warning for an unused local runtime. Test local and paired selection, skipped setup and errors with `swift test --package-path apps/desktop --filter Soma`. Manual: real OIDC approval and end-to-end hosted chat after both deployments.

## Review focus

No cross-runtime effects on failed or replaced authorization. No trusting a verification URL from a different origin. No automatic fallback to broader credentials after revocation. No account-wide revocation when disconnecting one runtime.

## Deviations

- Account preferences rank below the environment and settings files, so those stay explicit overrides. Manually configured tokens do not use them.
- An inference token cannot read `/v1/limits`. Sidebar usage is therefore empty for new connections.
- Reconnecting does not revoke the runtime's earlier token: active work may still use it.
- The environment-only Provider Setup section, its model and its tests were removed. `callosum read readiness` is unchanged.
- Not verified: real OIDC approval and hosted chat, which need both deployments.
