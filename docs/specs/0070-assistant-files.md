# Assistant files

**Status: Accepted** 2026-12-22 · follows #18 (closed). Crumble will be migrated one way and retired, and each assistant gets one `MEMORY.md`.

An assistant's instructions and memory are two Markdown files in its private directory. The user edits them with any editor; the assistant edits them in its main chat with its ordinary file tools. A Crumble bot moves over by importing its profile folder.

At `c2217bf`, instructions are in SQLite ([0057](0057-assistant-profiles.md)) and memory is one registered file of up to 4096 bytes per note ([0042](0042-markdown-memory.md)). The main chat already loads that memory (`internal/history/assistant_chat.go`), but no run can write it. The format comes from crumble@4b00d6f0 `apps/server/src/bot-store/profile-folder.ts`. We adopt it as our own and do not track later Crumble changes ([ADR 0002](../adr/0002-no-compatibility-obligation.md)).

## Files

```
$CALLOSUM_HOME/assistant-chats/ASSISTANT_ID/
  SOUL.md      YAML header (version: 1, name, description), then standing instructions
  MEMORY.md    free-form Markdown, at most 32,000 characters
  avatar.json  optional avatar definition ([0061](0061-avatar-proposals.md))
```

This is the existing working directory of the main chat ([0058](0058-standalone-assistant-chats.md)), so file tools reach all three files without a new tool or a wider boundary.

- **The files are authoritative** for description, instructions and memory. SQLite keeps no copy of them. It stays authoritative for identity, unique name, archive state, selected skills, projects, responsibilities, integrations and history. The `name` in `SOUL.md` is informative; editing it renames nothing.
- **Skills stay in SQLite** because they refer to what is installed on this machine. **Avatar designs live in `avatar.json`** and can be edited in main chat, with a text editor, or through Apply ([0061](0061-avatar-proposals.md)).
- **Creation** writes both files. `MEMORY.md` starts empty.

## Behavior

- **Reading.** Every new turn or run that receives assistant memory today reads the current `MEMORY.md`. Instructions keep the scope defined in 0057. Memory is quoted as context, not as instructions. An edit applies from the next turn; earlier prompts are unchanged.
- **Writing.** The main chat tells the assistant what the two files are for and to record durable facts when asked or clearly useful. The edit is an ordinary, visible tool call in the transcript. Project work does not get write access to the files through its file tools. Native shell access is not sandboxed ([ADR 0011](../adr/0011-trusted-agents.md)).
- **Conflicts.** A save that carries the revision it loaded is refused when the profile has changed since, and the desktop keeps the draft. The desktop always sends it; for the CLI it is optional.
- **Damage (SOUL.md and MEMORY.md).** A missing, oversized, non-UTF-8, linked or unparsable file refuses the turn before any model request and names the file to repair. It is never replaced with defaults or an older value.
- **Privacy.** Diagnostics name files, never their contents.

## Replaced commands

`assistant remember NAME "text"` appends to `MEMORY.md`. `assistant memory-path NAME` prints its path. `forget`, `migrate-memory` and memory IDs are removed: to forget something, edit the file. This drops per-fact dates and tombstones. Earlier prompts and backups may still contain removed text.

## Move existing data

An assistant from before this spec refuses turns until it is migrated. An explicit, repeatable `assistant migrate-files` writes instructions to `SOUL.md` and active notes, oldest first, to `MEMORY.md`. It never overwrites a differing file, verifies what it wrote, and only then switches that assistant over. An interrupted run can be repeated. Forgotten notes are not exported. Original notes are left in place for the user to delete.

## Import a Crumble bot

`callosum assistant import FOLDER [--name NAME]` reads an extracted **Download profile** archive and creates one new assistant. It is offline and starts no work.

- `SOUL.md` and `MEMORY.md` are copied. `avatar.json` is converted to a custom avatar; its eye color is dropped.
- Everything is validated first. An invalid file or taken name creates nothing. `--name` resolves a taken name.
- An avatar Callosum cannot draw does not block the import: the assistant gets its default look and the command says so.
- Import never updates an existing assistant.

## Non-goals

Export, two-way sync, memory search, automatic extraction, and undo beyond the transcript. Crumble chats, schedules, credentials, integrations and workspace files are not in its profile archive; retiring Crumble needs a separate inventory of which of those must survive.

## Decisions

1. **One memory.** Responsibility-scoped notes are dropped. Migration merges them into `MEMORY.md` under a heading naming the responsibility, so every run of the assistant sees them.
2. **One location.** `CALLOSUM_MEMORY_DIR` is dropped: file tools and the main chat need the files in the assistant's directory.

## Slices and acceptance

Use temporary data directories and scripted inference. Each slice needs a direct runtime test as well as CLI checks.

1. **Files and migration.** An outside edit to either file appears in the next model request. Another assistant's files never do. Damaged files refuse the turn before dispatch. Migration survives interruption, skips forgotten notes and refuses to overwrite. A stale desktop save keeps both the file and the draft.
2. **Assistant edits.** A scripted main-chat turn edits `MEMORY.md`; after a restart, the next turn's request contains the new text without the user repeating it.
3. **Import.** A real exported folder produces an assistant whose first turn contains its instructions and memory. Bad input and a taken name leave no assistant behind.

On acceptance, this supersedes 0042, the instruction storage in 0057, and "no run writes memory" in [0021](0021-assistants.md).

**Slice 1 verified 2026-12-22:** `internal/runtime/memory_test.go` (outside edits, isolation, damaged files, stale saves), `internal/history/assistant_files_test.go` (migration), and `scripts/memory-smoke.py` and `scripts/memory-upgrade.py` against real binaries. Slices 2 and 3 are open.
