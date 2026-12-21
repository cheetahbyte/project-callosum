# Project chat events — spec 0053

- Runtime concurrency worker owns internal/runtime/durable.go, inference and related admission code, focused direct tests. Preserve writer exclusion while a dedicated chat can converse without local tools when busy.
- Desktop worker owns apps/desktop Swift and tests. Consume project_session acceptance and project_session_end terminal progress on the existing stream. Release composer, keep monitoring independently, show outcomes and preserve cancellation. Test interleavings.
- History worker owns history, runtime/clientread*, saved session query and context helper. Read assignment outcomes in the source chat. Test attribution and replay.
- Coordinator owns project_chat.go, events.go, cmd/callosum, integration tests and docs. Run combined checks after focused worker checks. No staging, commits or issue edits.
