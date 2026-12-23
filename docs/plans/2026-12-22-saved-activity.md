# Saved reply activity (#19)

**Goal:** [0076](../specs/0076-live-activity.md) should remain useful for a settled turn. `5df5b80` shows just two generic tool families for twelve operations, because `TranscriptTurns` returns DISTINCT tool and the Mac loses operation detail on reopening. Preserve payload privacy ([0008](../specs/0008-work-history.md)) and old clients. No recovery of arguments from history.

## Tasks

1. Go worker: own Go, SQL, migrations and Go tests only. Add optional `activity_summary` array to saved turns alongside unchanged `activity`. Entries contain `tool` string, optional `action` safe desktop enum, `count` integer, `failed` integer and `unknown` integer. Aggregate by tool/action, in first-use order. Preserve only validated desktop action kinds for new runs; old runs still have counts and outcomes. Add optional `action` to live activity operation JSON. No inputs, paths, output or titles in new metadata. Check with direct non-CLI transcript and privacy tests, targeted lint and race.
2. Mac and docs (coordinator), independent given the above contract. Update reply summaries, distinguish remote operations live and after reload, avoid a duplicate generic list over full live details. Test old transcripts and the twelve-operation example with `swift test --package-path apps/desktop --filter Activity`. Run full repo checks at integration. Manual: open the earlier calculator turn in an updated app; compare counts to Activity.

## Deviations
