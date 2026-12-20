# 0034 — One upgrade path for jobs, Code Mode and context masks

**Status:** Proposed · **Issue:** [#2](https://github.com/cheetahbyte/project-callosum/issues/2)

Three development branches each added a different history migration as schema version 8: background jobs (`callosum/daily-jobs`), Code Mode operation links (`callosum/daily-code-mode`) and context masks (`callosum/daily-recall`). A store written by one of them could not be opened by another, and opening it with a sequence that numbered the migrations differently would have run the wrong migration or failed partway. This spec fixes one sequence on `main` that every branch builds on, and defines what happens to a store any of them already wrote.

## The shared sequence

| Version | File | Source |
| --- | --- | --- |
| 8 | `0008_jobs.sql` | `624f92f:internal/history/migrations/0008_jobs.sql` |
| 9 | `0009_code_mode.sql` | `85283fc:internal/history/migrations/0008_code_mode.sql` |
| 10 | `0010_context_masks.sql` | `a7dc98d:internal/history/migrations/0008_context_masks.sql` |

The SQL is byte-for-byte what each branch shipped. Each file only adds schema and the three are independent, so their order changes no table definition. Later features take the next numbers from this sequence and never reuse one: assistants took `0011` ([0021](0021-assistants.md)). This change adds only the schema and regenerated sqlc code. The features that use it stay on their branches.

## Behavior and acceptance

- **Fresh store.** `history.Open` creates the store with `jobs`, `operations.parent_id` and `context_masks` (version 10 here; later migrations follow).
- **Upgrade from main (version 7 or earlier).** The migrations run in order, one transaction each, as before. The upgraded schema is identical to a fresh store's schema, and every saved row and column keeps its value. Earlier runs still read back, and their conversations can still be continued.
- **A store at version 8 is identified before anything is written.** Its full schema, including the SQL text of every table and index, is compared with the schema that versions 1 to 7 plus each of the three migrations would produce. The schema has to match one of the three exactly.
  - It holds `0008_jobs.sql`, as on `main`: versions 9 and 10 run as usual.
  - It holds the Code Mode or context-mask migration: the two migrations it lacks run in one transaction. Before committing, the transaction checks that the result matches a fresh version 10 schema exactly, then sets version 10. Every existing row is kept: jobs, `parent_id` links and context masks of the branch included.
  - Anything else (no new schema, two branch schemas at once, an edited table, an unknown extra table) is refused with `ErrDiverged` before any write. The file is not changed and nothing is guessed.
- **A reconciliation that would not reach the shared schema rolls back.** The store stays at version 8 with its schema and data unchanged, and `ErrDiverged` is returned.
- **Older builds.** A branch build that opens a store at version 9 or 10 refuses it with `ErrUnsupported`, as for any newer store. It never rewrites the store.

## Non-goals and gaps

- Versions 9 and 10 are assumed to come from this sequence. No branch shipped a migration at those numbers. A future branch that does must coordinate in an issue first.
- The schema comparison is exact. A version 8 store whose earlier tables SQLite stored with different text would be refused rather than reconciled. That fails closed and loses nothing.
- No downgrade. Copy the store before opening it with a newer build if you need a branch build to read it again.
- Only the schema is reconciled. Jobs, Code Mode and context masks are implemented on their branches.

## Proof

Run directly against `internal/history` with synthetic fixtures (`internal/history/migration_test.go`):

- `TestFreshStoreHasJobsCodeModeAndContextMasks`
- `TestVersionSevenStoreUpgradesToSharedSchemaWithHistoryIntact`: a saved agent run with a request and operations. Afterwards its schema equals a fresh store's, the column dump before and after matches, the run reads back and its conversation can be continued.
- `TestBranchVersionEightStoreReconcilesKeepingItsRows`: one store per branch, each holding a row of its own schema (a job, a `parent_id` link, a context mask). It reaches version 10 with the fresh schema, keeps all data and stays stable when reopened.
- `TestUnknownVersionEightStoreIsRefusedUnchanged`: five divergent schemas, each refused with `ErrDiverged` and left byte-for-byte identical.
- `TestReconciliationThatMissesTheSharedSchemaRollsBack`: migrations whose order matters fail the check before commit. The version, schema and data stay unchanged.

Disabling the check before commit, or the version 8 identification, makes these tests fail.
