# 0097 — Choose a new chat’s runtime and Computer

**Status:** Accepted for implementation · M8 · extends [coding sessions](0083-coding-sessions.md) and [connections](0079-topology.md) · #19

At `7518c14`, the Mac composer labels the destination “This computer”. [Machine selection](../../internal/runtime/session_machine.go) already resolves a paired Computer and workspace, refuses unavailable targets and pins the selection on resume. [Host admission](../../internal/hosted/http.go) rejects remote coding options. Follow the [separate roles](../adr/0014-computer-roles.md) and [owner routing](../adr/0015-unified-client.md) decisions.

## Agreed behavior

For new ordinary chats choose the runtime that owns the conversation, then where its tools execute. The Mac mini is a Computer only: it needs no runtime. An explicitly paired personal runtime is a separate choice. Show that runtime’s own checkout, never imply a local project was copied. Use a Computer’s advertised workspace. No automatic transfer, pairing or sandbox provisioning. A workspace is not an OS sandbox.

Use a one-chat override, then the project default, then the global Mac default. Without saved preferences preserve existing behavior. An explicit local choice restricts tools to the runtime computer. Continue saved work at its owner with the same machine, even if a preference changes. Assistants keep their own routing. Settings and selectors show useful names, distinguish duplicate names and preserve missing choices visibly.

## Runtime proof

[Direct runtime tests](../../internal/runtime/session_machines_test.go) cover discovery and the saved machine. [Paired-client tests](../../internal/hosted/session_machines_test.go) use real loopback pairing, including identical names, disconnection, command cancellation and credential revocation. [The CLI test](../../cmd/callosum/chat_destination_test.go) checks the selected guest receives both shell writes across resume, that the owning checkout stays untouched and that a second client sees the same machine.

[Desktop tests](../../apps/desktop/destination_test.go) cover choosing with the keyboard, global and project defaults after relaunch, a one-chat override, disconnects, wrong-target prevention, steering and stopping. A draft opened from an explicit local checkout stays on this Mac rather than switching to a paired runtime default. Paired runtime chats use that host’s served folder. They do not yet support attachments, skills, queues or side chats.

## Checks

- Select a local runtime and a paired Computer. Verify a real file operation on that target, not in the local checkout. Disconnect and verify the refusal preserves the draft. No silent fallback or blind replay.
- Pick a paired runtime. Only its advertised Computers are valid there. Observe replies, stop a run, reconnect and reopen the saved chat on that exact runtime. Refuse unavailable options before sending. Never treat a remote checkout as a local path.
- Change global and project defaults independently, override a single draft, relaunch, and resume the original conversation without moving it. Test the UI against disposable hosts and scripted inference.
