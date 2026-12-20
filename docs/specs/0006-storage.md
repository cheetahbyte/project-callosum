# 0006 — Durable local storage

**Status:** Accepted · **Milestone:** M2.1

Open the same installation after a restart without a daemon. The first consumer is [conversation history](0007-conversations.md), not a general persistence API. Use [one SQLite database](../adr/0008-local-storage.md) in a private local data directory, independent of the working directory. Use `modernc.org/sqlite` based on the [isolated experiment](../../experiments/sqlite-drivers/). See [restart evidence](../research/persistence-recovery.md) for the distinction between a process crash and power loss.

## Acceptance

- A first durable invocation creates a private directory and database. A second process can reopen them and read committed data. Support an explicit data directory for tests and independent installations. Never take its location from an untrusted repository.
- Help, rejected input and explicit `--ephemeral` runs neither create nor open application storage. They work with an inaccessible data directory. Test with both an absent directory and a deliberately invalid database.
- Two processes racing first use must not apply a migration twice. An existing database opens without changing its logical contents. A failed migration leaves both data and schema version at the last successful boundary. A newer unsupported schema, corrupt file or non-database fails visibly without reset or replacement.
- Overlapping writes either commit intact or fail with a bounded, actionable error. Enforce referential integrity on every connection. A read during a slow model response must not wait on network I/O. Never hold a transaction across inference, user input or tool work.
- Kill a child process between related changes. Reopen from another process and verify all or none of the changes. Test lock contention and cancellation against real temporary files rather than an in-memory substitute.
- Report storage failures separately from model failures, without SQL parameters, messages or credentials. Never silently fall back to ephemeral operation.

## Scope

Use explicit versioned migrations and test FTS5 support. Search UX, backup commands, indexing every payload, remote synchronization, object storage and a general event framework are not prerequisites for a first conversation.
