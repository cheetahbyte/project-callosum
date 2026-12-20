# SQLite drivers: modernc vs. mattn with FTS5

**Question:** Is `modernc.org/sqlite` a good default for Callosum’s [embedded store](../../docs/adr/0008-local-storage.md), compared with a cgo/FTS5 build of `github.com/mattn/go-sqlite3`? Mattn is the comparison baseline; the project CLI does not have SQLite linked yet.

## Reproduce

From the repository root, run `sh experiments/sqlite-drivers/run.sh`. It requires Go 1.27+, Python 3.9+, and a working C toolchain for mattn. Neither driver was in the existing Go module cache. The pinned versions were downloaded from the public Go proxy into `.work/`, verified with `go mod verify`, and recorded in this module’s `go.mod` and `go.sum`. The first run may need network access; repeat runs can use the experiment cache. The runner also keeps its binaries and scratch directories in `.work/`. It deletes the temporary synthetic databases after each run; `.work/` can be removed to reclaim the cache. There are no installs, production data, or model calls.

- **modernc:** [`v1.64.0`](https://proxy.golang.org/modernc.org/sqlite/@v/v1.64.0.info), SQLite `3.54.1`, `CGO_ENABLED=0`.
- **mattn:** [`v1.14.55`](https://proxy.golang.org/github.com/mattn/go-sqlite3/@v/v1.14.55.info), SQLite `3.55.0`, `CGO_ENABLED=1`, `-tags mattn,sqlite_fts5`. The [driver tag](https://github.com/mattn/go-sqlite3/blob/v1.14.55/sqlite3_opt_fts5.go) enables FTS5 in its bundled SQLite. SQLite versions were read from `sqlite_version()`. Both builds used default unstripped executables and `-buildvcs=false`; neither links to system SQLite (`otool -L`).

## Procedure

- **Fixture and FTS5:** Seed one 6,770,688-byte database with 50 conversations × 200 synthetic 512-byte messages. Use a `(conversation_id, seq)` index and an external-content FTS5 table (`unicode61`), maintained by an insert trigger in the same transaction. Both drivers must return the expected row for a known token, no rows for an absent token, and the expected 125 matches for newly written messages after checkpoint, close, and reopen. The runner aborts if an assertion fails.
- **Warm startup:** Alternate driver order on one fixture. Discard two launches per driver, then sample 30 fresh processes per driver. Python times spawn through process exit and capture of tiny JSON output; the Go timer covers `sql.Open` through scanning the first useful row (so it includes the lazy connection open and query, but excludes runtime startup and DB close). No cache drops; the open probe uses the persisted WAL mode without the workload-only PRAGMA calls.
- **Recent conversation load:** Four serial, alternating-order trials per driver, each on a fresh copy of the same fixture and a single connection. After 20 untimed reads, time 250 queries per trial. Each executes the prepared indexed query and scans and checks the newest 50 rows, including their 512-byte bodies, for the same conversation.
- **Durable insert:** On that same trial copy, discard five warm-up commits, then time 120 single-message transactions from `Begin` through `Commit`, including FTS5 indexing. Settings: 4 KiB pages, `journal_mode=WAL`, `synchronous=FULL`, `fullfsync=ON`, `checkpoint_fullfsync=ON`, `wal_autocheckpoint=0`. The explicit truncating checkpoint is outside the timer. See the [SQLite PRAGMA reference](https://sqlite.org/pragma.html) for sync and checkpoint semantics.

## Measured results

Two executions on 2026-12-20 UTC (11:42:20 and 11:42:53 start stamps); Apple M4 Pro, macOS 27.3 (26C62), `darwin/arm64`, Go `1.27.5`, Apple clang `21.0.0`, Python `3.15.3`, local APFS. Both drivers passed all FTS5 assertions in both executions. Binary sizes were identical across executions: **10,974,034 bytes** for modernc and **8,850,658 bytes** for mattn (mattn smaller by 2,123,376 bytes, about 19%).

Values are median / empirical p95 (nearest rank), pooled within each execution and driver. `n` is per driver **per execution**.

| Metric | n | Run 1 modernc | Run 1 mattn | Run 2 modernc | Run 2 mattn |
| --- | ---: | ---: | ---: | ---: | ---: |
| Warm process launch to exit (ms) | 30 | 3.279 / 5.217 | 3.317 / 4.969 | 3.720 / 4.802 | 3.654 / 4.063 |
| In-process DB open + first row (ms) | 30 | 0.414 / 0.605 | 0.400 / 0.636 | 0.459 / 0.893 | 0.443 / 0.502 |
| Durable insert transaction (µs) | 480 | 4051.916 / 5048.083 | 4004.146 / 5027.125 | 4032.709 / 5072.458 | 4034.541 / 5130.833 |
| Recent conversation load (µs) | 1000 | 57.459 / 75.209 | 47.730 / 71.083 | 55.292 / 85.084 | 47.605 / 93.833 |

**Limitations:** Warm, single-host synthetic comparison, not a cold-start, contention, checkpoint-throughput, crash/power-loss, or production workload test. Full-sync settings were verified via PRAGMAs, not by observing storage flushes. Different SQLite releases and build options confound driver-only attribution; binary sizes are for the harness, not Callosum. Repeated reads reuse the same data and connection and are not independent; read trial medians ranged from 24.7 to 59.2 µs (modernc) and 24.0 to 56.9 µs (mattn), with p95 ordering reversing across runs. Startup p95 has only 30 samples per run.

**Verification:** Both benchmark runs completed. Root CLI build, `go test ./...`, `go test -race ./...`, and `go vet ./...` passed using read-only module mode and experiment-local caches. The root `go.mod` and `go.sum` hashes were unchanged. The experiment’s two variants also passed `go vet`; behavioral checks are built into the runner.

**Recommendation:** Use modernc as the provisional default. It passed FTS5 without cgo, and warm startup and durable commit times were close on this host. Mattn saved about 2.12 MB and had lower pooled read medians, but trial ranges overlapped. Revisit if release binary size becomes binding, or if target-platform cold startup, longer histories, or mixed read/write workloads show a meaningful gap.
