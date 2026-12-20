# M1.3 · Explicit workspace writes

**Goal:** `callosum --ephemeral --allow-write "prompt"` offers list, read, write and edit only for the working directory. Mutually exclusive with `--read-only`; neither implicit access nor shell. See [local tools](../specs/0004-local-tools.md) and [authority](../adr/0010-authority.md).

## Contracts and tasks

1. Opus owns internal/localtools. Keep Open read-only, add OpenWritable with the same signature. Return `revision` on writable reads and successful mutations. `write(path, content, revision?)`: omitting revision creates exclusively; replacement requires matching observed revision. `edit(path, old, new, revision)` replaces one exact unique match. Protect the workspace at access time, reject stale or unobserved edits, serialize writers, keep changes bounded, avoid partial writes, honor cancellation. Test temporary files and failure paths. No persistent run history.
2. Opus owns internal/inference. Add RunWithWrites with RunWithTools signature. Offer and dispatch exactly these extra tools only there. Validate batch, authority and arguments; expose changed relative path on successful tool event as ToolInfo.ChangedPath without payloads. Test with offline provider; do not retry mutations. Independent of task 1.
3. Coordinator owns CLI, wires both after 1 and 2. Sol owns README. Exercise opt-in, denial and read/edit round trip in disposable checkout. Build, test, race, vet; live tests only on synthetic data. No shell, durable recovery, or sandbox promises.
