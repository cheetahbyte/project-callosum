# 0084 — Session authority and delegation

Implementation for #9. See [the decision](../adr/0018-session-authority.md). The user asked for assistant → ordinary coding chat → optional lead → worker, without introducing arbitrary quotas or blanket restrictions on building and testing. Extend [delegation](0014-delegation.md) and [coding sessions](0083-coding-sessions.md). Keep [personal runtime ownership](../adr/0012-personal-runtimes.md).

The runtime gives the assistant assigned-project start and scoped control tools. A coding root may delegate a brief to a worker (default) or lead. Only a lead may delegate again, to workers. The runtime validates roles at dispatch. Existing tool payloads, result delivery, cancellation, recovery, deadlines and shared tree counts continue to apply. No new numeric limits. Standalone human prompts still work.

Ordinary agent shells must not be a second orchestration path. Protect runtime state and control access without disabling ordinary build/test commands. Document any residual same-account trust honestly; a client-side check cannot authenticate a person. Verify a real shell command, a refused nested launch before inference, assistant-started delegation, child result delivery after reload and denied role escalation.
