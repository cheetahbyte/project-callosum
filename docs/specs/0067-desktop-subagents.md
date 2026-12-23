# 0067 — See subagents and conversation state in the desktop

**Status:** Accepted for implementation at the user's request · **Milestone:** M8

When the displayed conversation has something to report, show an **Overview** card at the top right below the toolbar. It stays in view when users scroll, type, click elsewhere, or the work finishes. There is no popover arrow or full-height pane. It opens where it fits beside the transcript. Elsewhere it starts as a one-line pill, and when opened its height is added above the messages, which scroll under it; leave the composer clear.

The card has up to three sections, each shown only when it has content:

- **Changes.** The checkout's branch and the added and removed lines of its review; choosing it opens Review. Untracked files are counted separately because the review lists them without contents, and a cut diff makes the counts lower bounds (≥). The review reloads when a turn settles, when the conversation changes and when the app becomes active. Assistant chats have no Changes section.
- **Context.** How much of Callosum's context limit ([0011](0011-context-management.md)) the saved turns take up in the next turn, from the optional `context: {bytes, limit}` of `read conversation`. Shown as a bar and a percentage. It is not the model's token window.
- **Subagents.** One line each: a friendly name such as “Quiet Otter” and its state, with the brief as a tooltip and nested work indented. Failed, cancelled, interrupted, stopped and unresolved states stay distinct. The runtime derives the name from the agent ID, so it is stable but not unique; it is a label, never an identifier. Rows do not expand; run details are in Activity.

The toolbar can hide or show the card.

Read the runtime’s durable delegation links ([0014](0014-delegation.md)), not transcript prose or tool calls. Read on conversation entry, when a tracked turn starts or settles, and when shown again. While visible or waiting for the first delegate, poll only during tracked work or when the latest durable read reports a running delegate. Do not poll a hidden, inactive, or settled conversation, and never show stale rows after navigation. Reopen the conversation or toggle the panel to recheck work started elsewhere. Missing data or a read failure is not a verified empty roster. No changes to delegation controls, the composer, the inspector, or the updater.

## Proof

The checks below predate the Overview card and describe the earlier Subagents panel, except where noted.

- `go test ./internal/runtime -run TestReadConversationReportsContextUsage` checks context usage against the terminal's figures and its growth over two turns (Overview card).

- `go test ./internal/history ./internal/runtime -run 'TestConversation(Delegations|Subagents)'`
  passes. The gated runtime fixture checks real briefs, nesting, live and saved
  outcomes, cancellation and reload. The history test distinguishes unresolved
  and recovered runs without inferring an outcome from disconnect.
- `swift test --package-path apps/desktop-old --scratch-path apps/desktop-old/.build/subagents-panel-qa/swift`
  passes, including decode, summary, and refresh-policy tests.
- An offline scripted helper drove the real desktop window in light and dark. The assistant chat panel appeared without a click, kept **3 running / 1 done** through typing, scrolling, and an outside click, then stayed at **3 done** after settling. Helper reads stopped once settled. A nested failure was visible in the expanded panel at the minimum window width (760 pt), with the transcript and draft still accessible. Switching to an empty chat removed the old roster; returning and toggling restored it. The coding chat showed four icons and **4 done**. Local screenshots and script results are under `apps/desktop-old/.build/subagents-panel-qa/`. No live inference was used.
