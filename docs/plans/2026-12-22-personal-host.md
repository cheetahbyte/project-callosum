# Personal hosted chat (#13)

Goal: chat from the Mac with an assistant on a personal host, quit during a reply and reopen to the saved result. Prove a second person's host stays independent. Sources: ADRs 0012–15 and specs 0017, 0058, 0072–74. User authorized implementation of this slice. No Computer scheduling, project sync, proxy or deployment on the user's actual host.

## Tasks and ownership

1. Hosted main chat (independent): backend owner, internal/hosted, internal/runtime, internal/history and cmd/callosum/hosted*.go. Use existing runtime assistant chat and authenticated remote service. Test list, read, send, request retry, disconnect, stop and reload with scripted provider. No new execution engine.
2. Device enrollment (independent): pairing owner, internal/remote, new enrollment files in internal/hosted and cmd/callosum. One-use pinned enrollment, private credential storage, rejection and revocation tests. Coordinate route wiring with 1.
3. Mac client (depends on 1,2 contracts): desktop owner, apps/desktop only. Unified sidebar and chat including same-ID collisions and disconnect. Test with swift test --package-path apps/desktop.
4. Provisioning (depends on 1,2 CLI): Linux owner, new managed service files. Two isolated service configurations, no global tokens. Verify in temporary fixtures only. Soma device flow is a separate integration slice.
5. Coordinator integrates, checks two independent endpoints, documents commands and runs project checks. Manual: real Tailscale Linux reboot and Mac sign-in.

Test-first per behavior. Use focused go test and targeted -race during development. Coordinator alone edits plan, root CLI routing and specs. No commits. Resolve cross-task interfaces before dependent work.

## Interfaces and checks

- Enrollment owns `deviceCommand(args []string, out, errOut io.Writer) int`, `device invite [--socket PATH] NAME` and `device redeem` (opaque invitation on stdin, enrollment JSON on stdout). `remote.Enrollment` adds `address` (host:port). Desktop keeps it in Keychain, not arguments. Enrollment owns the remote listener's redemption route and local invitation route.
- Backend owns `host assistant --credential-file - list|chat-show ID|chat ID MESSAGE|stop ID`, stdin enrollment, assistant-compatible output. Desktop uses this from the paired runtime, never the default local command on failure.
- Provisioning owns `serverCommand(args []string, out, errOut io.Writer) int` and invokes `host serve --listen HOST:PORT --socket PATH` under each service identity.
- Integration: `go test ./cmd/callosum -run '^TestPersonalHostPairingIsolation$'` (initial failure: device invite status 2). Pair two clients with identical device names, see only their own assistants, revoke one and check the other still works. Run the full Go checks from AGENTS.md after integration, plus desktop tests.

## Deviations

- The registry handles redemption before authenticated routing; no additional listener is needed. The Mac stores credentials in Keychain and uses enrollment on stdin.
- The first Mac slice covers main chat text only. It reloads history after launch, but unconfirmed sends retain their request ID only within the session. Assistant creation is a host-side step. Soma device sign-in followed as a separate slice from the Mac; see [operator guide](../managed-hosting.md).
- The two-host CLI check passed, including revocation with identical device names. The managed service test uses real processes under the test identity and substitutes systemd and user administration; it does not prove OS isolation.
- Fixed a nondeterministic negative authentication fixture: changing the first character to `x` did not invalidate a credential already starting with `x`.
