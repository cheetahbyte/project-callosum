# Parallel workflows (#11 #13 #14 #16 #18 #19 #20)

Base 7dc8bee, [spec 0040](../specs/0040-personal-workflows.md). Independent worktrees. No new migrations. New CLI entry points use separate cmd packages or new files; integration owns root dispatch.

- A-watch: runtime observer and assistant watch adapter. Direct counted cancellation and dedup tests.
- A-proof: scripts/recurrence-restart.py, offline cross-process owner loss and missed intervals.
- B-route: runtime continuation of unambiguous responsibility work, typed refusal for conflicts. Use normal durable admission and attribution.
- B-find: runtime search over attributed work and offline CLI output. Current checkout only.
- C-pair: operator CLI atop internal/computer, pairing and actual scripted runtime workspace read across processes. Keep backend behavior headless.
- C-disposable: headless managed disposable container lifecycle, scoped owner, immutable identity, reconnect and explicit safe retirement. Test with synthetic engine only here.
- D-access: configuration and explicit remote serving, pairing and revocation for hosted clients. Preserve existing socket workflow.
- D-web: authenticated loopback browser client using hosted.Client and embedded static assets, with direct adapter tests.
- D-message: authenticated messaging adapter using hosted.Client, signed inbound messages and idempotent delivery. Loopback proof only.
- Integration verifies Go, SQLC, Swift and smoke checks, including cross-client continuation. Keep branch commits separate through review. No external accounts, public listeners, live models or Docker operations in tests.
