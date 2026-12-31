# Preserve inference history and bound provider context

Durable inference records intent before dispatch and settlement before admitting more work. A history failure stops the run, even if cancellation arrives concurrently. Recorder calls outlive the run’s cancellation so a normal stop does not become a history failure. This preserves the distinction between work that never started and work whose effect is unknown, without retrying an external action. See [run lifecycle](0006-run-lifecycle.md) and [recovery](0009-recovery.md).

A durable request masks tool output only when it needs space. It starts with older, already-answered results and aims below the limit so provider caches are invalidated once per batch rather than request by request. If that is not enough, it can also mask fresh tool payloads. The transcript keeps the original when retention allows; recall reads it in bounded pages without executing the tool again. Screenshot trimming likewise drops multiple older images at once to avoid changing the cached prefix on every request.

Inference does not add a catalog request to run admission. When the reasoning-effort check already reads the selected model’s advertised context window, inference budgets one byte per token and reserves a quarter for framing, tool schemas, and output, up to 4 MiB. Without that metadata it keeps the local defaults: 750,000 bytes for the known million-token Claude models and 256 KiB otherwise. Offline context views use those same local defaults.

The Soma provider name is fixed so configuration cannot turn a literal credential into an environment lookup or file read. Target validation also rejects dollar-prefixed tokens.
