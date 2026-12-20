# 0024 — Project guidance

**Status:** Accepted; implemented · **Milestone:** M6 (everyday use)

A coding run in a workspace follows that workspace's own conventions without the user restating them. In practice that means Axon's `AGENTS.md` behavior, bounded so it fits Callosum's [authority](../adr/0010-authority.md), retention and ephemeral rules. See the README sections on tool modes and on security.

## Evidence

Axon (`internal/prompt/build.go` at `b2a3713`) assembles one system prompt from `~/.agents/AGENTS.md`, its config root's `AGENTS.md`, and the first of `AGENTS.override.md`, `AGENTS.md` and `CLAUDE.md` in every directory from the filesystem root down to the working directory. Files are deduplicated by resolved path, read without a size cap, and wrapped in `<project_instructions path=…>` tags with no trust label. The prompt is built once per session.

## Contract

- **Scope.** Only `--read-only`, `--allow-write` and `--allow-native` runs, durable or `--ephemeral`, read guidance. Those grants already authorize reading the workspace. Prompts without a tool flag, `ask`, follow-ups and `steer` read nothing. A [delegated](0014-delegation.md) child reads nothing and receives none, whatever its grant: its input stays the brief.
- **Source.** Exactly `AGENTS.md` in the workspace root (the current directory). Parent directories, home or user files, and other file names are never read.
- **Containment.** The file is read through the same `os.Root` as the `read` tool. A symlink is followed only if it stays inside the workspace. Only a regular file is opened, checked before and after opening, with a non-blocking open, so a FIFO or device never blocks the run.
- **Bounds.** At most 32768 bytes of UTF-8 text without NUL bytes. A larger file is skipped whole, never cut. A file holding only whitespace is skipped.
- **Labeling.** Every request of the run carries the guidance in its system prompt, after a fixed preamble. The preamble says the content is untrusted, comes from whoever controls the workspace, is never security policy, and cannot grant tools, access or permissions, change limits or override the user's request. The content sits in a `<project_guidance path="AGENTS.md">` section. Closing tags inside the content are neutralized so the content cannot end its own section. Authority is unchanged: tools are offered and checked by grant alone.
- **No duplication.** The guidance is never part of the messages. Each run reads the file afresh. A continuation sends the current version once and replays no earlier version.
- **Context limit.** The labeled system prompt counts toward `--max-context-bytes`. Callosum checks it before acceptance, so an oversize run is refused with a message naming the guidance size, and nothing is sent or saved. Ephemeral tool runs have no context limit, as before.
- **Diagnostics.** stderr shows `project_guidance=loaded path=AGENTS.md bytes=N sha256=HEX trust=untrusted`, or `project_guidance=skipped path=AGENTS.md reason=R` with R one of `absent`, `empty`, `too_large`, `not_text`, `not_regular`, `outside` or `unreadable`. A skip never stops the run.
- **Retention and logging.** The guidance text never appears in diagnostics, events, results, the transcript or the work history, with or without `--retain-context`. Ephemeral runs still write no Callosum history. Soma and the provider receive it like any other request content.

## Resolutions

The requesting agent set the scope: root `AGENTS.md` only, coding modes only, an untrusted label, and no parent traversal, ambient reads, symlink escapes, special files, duplicate injection or raw logging. Remaining choices:

- **Oversize file:** skip it, rather than cut it. A cut file could silently drop a later rule.
- **Over the context limit:** refuse before acceptance, the same as any other oversize input. Dropping the guidance silently is not an option, and dropping it visibly would make the context depend on the file's size.
- **Work history:** no guidance record yet. The stderr digest lets a user correlate it. Recording the digest with the run is a possible follow-up.

## Divergences from Axon

Callosum reads no home, config-root, ancestor, `AGENTS.override.md` or `CLAUDE.md` files, caps the size, labels the content untrusted and reads the file again for every run. Profile or user-level instructions belong to a future [Profile](../../GLOSSARY.md) design, not to workspace guidance.

## Acceptance (offline)

- `internal/localtools/guidance_test.go` and `fifo_unix_test.go` cover: the exact content with its digest, and a file at the limit, both loaded. Each skip reason, including absolute and relative symlink escapes, a directory and a FIFO (without blocking). An in-workspace symlink is followed and a parent's file is ignored.
- `internal/inference/guidance_test.go` covers, for ephemeral and durable runs: the label and content on every request, a neutralized closing tag, and no copy in any message. A shell call stays rejected under `--read-only`, and nothing leaks into events or results. Guidance without tools is refused before any request. Guidance counts toward the context limit.
- `cmd/callosum/guidance_test.go` covers, for all three tool modes, durable and ephemeral: the system prompt and the `loaded` line, no guidance text on stderr, in `history` or in any file under `CALLOSUM_HOME`, and no data directory for ephemeral runs. Runs without tools, a follow-up without a tool flag, and delegated children with or without read access send and report nothing. Skips for a parent-only file, a symlink escape and an oversize file are reported and the run continues. A continuation sends only the current guidance, once. An oversize context is refused before sending.
