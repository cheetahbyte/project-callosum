# Switch models in place (#9, #19)

Base 2411cf4. [Spec 0044](../specs/0044-turn-models.md). Direct tests and isolated branches:

1. Core: internal/config, internal/history and internal/runtime. Request.Model already carries Upstream, Model, Effort. Support explicit saved switches while keeping endpoint, workspace, history, idempotency, active work and attribution. Own SQLC/migrations if needed. No CLI edits.
2. Terminal: internal/terminal + cmd/callosum CLI flags and terminal transport (not host or bridge). --upstream U; /model without automatic handoff. Adapt coupled CLI tests. Integration updates root docs.
3. Hosted: internal/hosted and cmd/callosum/bridge.go and hosted.go. StartRequest optional flat strings upstream, model, effort. Map into Request.Model with no endpoint/token override. Preserve receipt checks.
4. Desktop: apps/desktop only. Typed choices per send, local flags and hosted bridge, same flat JSON keys. Editable upstream/model, effort menu, remember defaults without secrets, guard draft and retries.
5. Delegation: internal/delegation, inference delegation schema and runtime tree only. Optional upstream, model, effort on delegate. Preserve inherited defaults and bounded execution. No new credentials or endpoint.
6. Integration: Fish launcher, tests and docs. Prove real two-target conversation via offline CLI, combine and verify Go, Swift and signed package. No live model or GUI.
