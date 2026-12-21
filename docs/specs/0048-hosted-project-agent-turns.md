# 0048 — Hosted project agent turns

**Status:** Accepted · **Milestone:** M7.1 · Follow-up to [#18](https://github.com/cheetahbyte/project-callosum/issues/18)

[Project agency](0036-project-agency.md) already supports explicit takeover and agent turns. Use the existing [host](0016-hosted-connectivity.md) to own one such turn beyond the lifetime of its client. Project setup, assignment, and takeover remain in the CLI. This does not start a daemon, introduce a coordinator, or change the desktop.

`POST /v1/project-agent-turns` on a durable host's private Unix socket takes the ordinary start fields plus `project_id` and `assistant_id`. `conversation_id` is required and must be exact. The assistant must be responsible for that conversation in the host's checkout. It cannot take over or send a follow-up implicitly. The reply is the ordinary start response; observe or cancel by run ID through the existing endpoints. No new remote authority is granted.

A request ID names one project-agent turn (not a revision of its instructions). Once accepted, reusing it for the same project, assistant, and conversation returns the original run even across a restart or change of holder. Use a fresh ID for new instructions or a different target. A different target with an already used ID is a conflict. An unaccepted request does not reserve the ID after refusal. Optional `expected_run_id` pins a fresh turn to a conversation revision.

Use a local route into the same host reservation and event path, with `runtime.AgentTurn` as the entry point. Expanding the ordinary start route instead would couple the paired protocol to agent selection for no benefit in this slice. Do not copy the contextual prompt construction or attribution logic into the host.

Acceptance: start direct work, take over explicitly, and run as that agent; disconnect and observe the same run from a fresh client; verify direct and agent attribution, busy refusal, target conflicts, and deduplication after restart. Paired clients cannot select this route.
