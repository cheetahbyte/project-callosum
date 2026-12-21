# 0037 — Check in on a responsibility

**Status:** Implemented for foreground owners · M7 · #11, #18, #19

Give an existing assistant one future time to investigate its responsibility. Return to the ADE, find the result under the assistant and open the attributed conversation. This extends [explicit triggers](0021-assistants.md); unlike [scheduled commands](0015-automation.md), this **does** start an agent and can incur model usage.

`callosum assistant schedule --trigger-id ID --at TIME --start-within 30s --timeout 5m RESPONSIBILITY_ID` keeps an explicit foreground owner. Show the due time and deadline while waiting. The timer is in memory only: cancelling or losing the owner before dispatch leaves no durable timer and nothing to replay. Never hold the workspace while waiting. At dispatch, within the half-open window only, trigger once through the existing runtime with fresh scoped memory. The timeout bounds the agent run, not the wait. Refuse an ended responsibility, a missed window or a busy workspace without automatic retries. Once accepted, ordinary run cancellation, history, duplicate protection and recovery apply. An ID identifies the trigger, not the timer.

Prove with a controlled clock, temporary workspaces and a scripted provider: zero calls before due, after cancellation, on a missed window or after ending the responsibility; one attributed result survives reopening; resending an accepted trigger does not repeat it. Verify the ADE opens only the linked conversation in the correct checkout, including after relaunch. Show unavailable or unaccepted work honestly.

No background daemon, recurring timer, new permission tiers, automatic publishing or new durable schedule schema.
