# Preserve inference history and bound provider context

Durable inference records intent before dispatch and settlement before admitting more work. A history failure stops the run, even if cancellation arrives concurrently. Recorder calls outlive the run’s cancellation so a normal stop does not become a history failure. This preserves the distinction between work that never started and work whose effect is unknown, without retrying an external action. See [run lifecycle](0006-run-lifecycle.md) and [recovery](0009-recovery.md).

A durable request masks tool output only when it needs space. It starts with older, already-answered results and aims below the limit so provider caches are invalidated once per batch rather than request by request. If that is not enough, it can also mask fresh tool payloads. The transcript keeps the original when retention allows; recall reads it in bounded pages without executing the tool again. Screenshot trimming likewise drops multiple older images at once to avoid changing the cached prefix on every request.

Inference does not add a catalog request to run admission. When the reasoning-effort check already reads the selected model’s advertised context window, inference budgets one byte per token and reserves a quarter for framing, tool schemas, and output, up to 4 MiB. Without that metadata it keeps the local defaults: 750,000 bytes for the known million-token Claude models and 256 KiB otherwise. Offline context views use those same local defaults.

Inference reads attachment images at request time from paths approved by its caller; the caller owns path trust, and unavailable files are detected when preparing the request. Catalog discovery shares one deadline across upstreams and returns results in upstream order regardless of completion order. Keep the first occurrence of a model ID to agree with admission, and bound pages to keep JSON results whole even with escaped IDs.

Use the run ID as Soma's tool session for conversation-holding upstreams, which otherwise reject tool requests. Close the session when a run that sent a request ends. Soma can substitute an empty reply when an abort does not settle; on cancellation, require usage or blocks before treating the upstream as having reported an outcome.

Keep the saved Soma endpoint spelling when a reconnect uses the same address apart from trailing slashes, so existing conversations retain their binding. Give a sign-in closing down a bounded grace period to return and revoke an unused credential rather than cancelling immediately.

The Soma provider name is fixed so configuration cannot turn a literal credential into an environment lookup or file read. Target validation also rejects dollar-prefixed tokens.
