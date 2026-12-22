# Inspect live activity (#19)

**Goal:** Replace opaque long-running chat status with inspectable work. **Source:** [0076](../specs/0076-live-activity.md). **Architecture:** extend the Go runtime and existing CLI/Swift progress flow; no process scraping or client-side execution. One Opus worker owns the entire vertical slice and focused tests. Parent handles combined checks.

## Decisions and constraints

Use bounded opt-in live data only for the observing client. No secrets or raw tool payloads in ordinary stderr, durable events or history. Keep older commands compatible. No real inference, deployments or commits. Preserve uncommitted changes including the batch-limit fix. Prioritize local project conversations (observed defect), share controls across supported chats. Never manufacture unavailable details.

## Tasks and acceptance

1. Live inspection, no blockers. Touch internal/localtools/shell.go:121 (shell execution), internal/inference and runtime progress, cmd/callosum, apps/desktop Kit and CallosumDesktopUI/Model/ReplyWork.swift:6 and Views/ConversationDetail.swift:274. Keep changes to the execution path narrow.
- [x] Test live command and output before exit with a temporary workspace and scripted provider; include silence, cancellation, bounded data, sentinel secrets and no leakage. Run focused `go test -race ./internal/localtools ./internal/inference ./internal/runtime ./cmd/callosum -run Activity` red then green.
- [x] Test visible progression and inspection without replay in the desktop model. Add expandable, keyboard-accessible UI with elapsed times, usage and Stop. Run `swift test --package-path apps/desktop --filter Activity` red then green.
2. Terminal outcomes, blocked by 1. Carry safe runtime causes to the same reply and check no stale command or false completion after failure/disconnect. Test these cases through the same seams. Manual: open a long-running chat on Mac and inspect it while the command is still alive.

## Review focus

Bounded memory, no new retention, fast tools not missed, cross-run isolation and cancellation under output pressure.

## Deviations

- **Transport.** Opt-in is the `CALLOSUM_ACTIVITY` environment variable, not a flag, because an older command refuses unknown flags. Previews share the private stderr pipe as separate JSON lines; ordinary lines are unchanged.
- **New package.** `internal/activity` holds bounding and redaction, so `internal/localtools` and `internal/inference` share it without depending on each other.
- **Separate sessions.** `ProjectAgentChat` and `AssistantChat` now also pass on previews of the sessions they start, so an opened session shows its work and offers Stop.
- **Assistant chats.** They previously showed no timers or tool activity. They now have the same collapsed row, as the spec asks for every working reply.
- **Hosted runs.** They show operations, durations and causes, without commands or output: the host log is retained and shared by its clients.
- **Order.** The first Swift UI was built before its tests, to show it to the user early. The tests were then checked by breaking run isolation, end-of-run settlement and the opt-in; each made them fail.
- **Saved failures.** The cause is shown while the app holds the run. A reopened conversation still points to Activity, because the transcript view has no failure text.
