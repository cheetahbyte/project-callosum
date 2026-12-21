# 0039 — Return to assistant results in the ADE

**Status:** Proposed · M7/M8 · #18, #19

Open an inbox for the selected checkout, see the latest recorded trigger of each responsibility across assistants, and open the exact linked conversation without another model call. Use the existing [inbox](0038-recurring-responsibilities.md) semantics; no scheduler dependency. No unread marker, background polling, new assistant or automatic execution.

`callosum read inbox` returns JSON `{"version":1,"items":[]}`. Each item has string fields `assistant_id`, `assistant_name`, `responsibility_id`, `trigger_id`, `triggered` (UTC RFC3339), `run_id`, `conversation_id`, `outcome`, and boolean `live`. Unaccepted items have empty run and conversation IDs, outcome `not_accepted`. Keep runtime ordering. No prompts, memory or tool content. Errors leave stdout empty.

Test empty, unaccepted and completed results, checkout switches during reads, a missing conversation, and preservation of drafts. The user can refresh explicitly. A stale response never navigates a different checkout. A fresh client can find the same run offline after restart.
