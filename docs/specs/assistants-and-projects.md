# Assistants & Projects

Covers persistent assistants, file-backed identity/memory/avatars, responsibilities and schedules, cross-project orchestration, peer messaging, projects, and coding sessions.

---

## Persistent Assistants

### Identity & Removal

- An assistant has a stable ID and globally unique name in `$CALLOSUM_HOME` (`0011_assistants.sql`). Identity grants no extra tools or initiative.
- `callosum assistant remove NAME` archives the assistant atomically (reserving its name and preserving history/attribution). Refused if the assistant has any unended responsibility, active project membership, or live work across any workspace.

### Authoritative Files (`SOUL.md`, `MEMORY.md`, `avatar.json`)

Located in `$CALLOSUM_HOME/assistant-chats/ASSISTANT_ID/` (also the working directory of the assistant's main chat):

- **`SOUL.md`** — YAML header (`version: 1`, `name`, `description`) + standing instructions.
- **`MEMORY.md`** — free-form UTF-8 Markdown (≤ 32,000 chars), quoted as context (never instructions) on every assistant run.
- **`avatar.json`** — optional preset or custom [bot-mascot](https://github.com/orbiq-one/bot-mascot) definition (v1/v2 paths, palette, features, ≤ 8,192 bytes; invalid files fall back to the last valid look or deterministic ID-derived default without blocking chat).

- **Edits & safety.** Users edit directly or via `assistant remember` / `assistant profile --set` (revision-checked to prevent stale overwrites). The assistant can edit its own files in main chat via ordinary file tools. Missing, oversized, symlinked, or unparsable `SOUL.md`/`MEMORY.md` refuses turns before dispatch.
- **Migration & import.** `assistant migrate-files` upgrades pre-file assistants idempotently; `callosum assistant import FOLDER [--name NAME]` imports an extracted Crumble profile archive offline.

### Skills

- Every tool-capable assistant run receives an index of available skills (≤ 100 skills, 300-byte descriptions) and a `load_skill` tool returning untrusted skill text on demand. Main chats see user skills; project runs also see project `.agents/skills` (user wins collisions). No per-assistant skill allowlist.

### Avatars & Custom Mascots

- In main chat, fenced `avatar` blocks preview valid preset or custom silhouettes (validated via `validate_avatar` / native renderer; no arbitrary SVG or scripts). Applying is an explicit user action against that chat's assistant ID; changing via file tools writes `avatar.json` directly.

---

## Responsibilities & Schedules

- **Responsibilities.** Scoped to one assistant and one workspace (`assistant assign` / `assistant end`). `Runtime.Trigger` is the single entry point: checks active state and workspace, records the trigger (`assistant-trigger:ID`), and runs an ordinary durable agent run in a new conversation. Ended responsibilities refuse new triggers while keeping history inspectable.
- **Foreground check-ins.** `assistant schedule --trigger-id ID --at TIME --start-within D --timeout D RID` waits in memory under a foreground owner and triggers once within the window (no durable timer, no writer lock while waiting).
- **Recurring responsibilities.** `assistant repeat --every D --timeout D RID` persists an interval; an explicit foreground `callosum assistant serve` claims and advances occurrences atomically without catching up missed intervals, bursting, or overlapping a busy workspace. `assistant inbox` / `read inbox` returns the latest trigger per responsibility offline.
- **Commit investigation.** `assistant on-commit --timeout D RID` watches local `HEAD` changes from its baseline (no network, no backlog replay), deduplicating by responsibility + commit SHA, and prompts for a four-line decision (`Finding`, `Evidence`, `Recommendation`, `Alternative`) readable via `read decision RUN_ID`.

---

## Main Chat & Cross-Project Orchestration

### One Main Conversation

- `assistant chat ID MESSAGE` / `assistant chat-show ID` runs the assistant's single persistent main conversation in its private directory. Loads `SOUL.md`, `MEMORY.md`, on-demand user skills, and assigned [MCP integrations](storage-and-tools.md#persistent-assistant-integrations)—never project `AGENTS.md` or project transcripts.

### Starting Work & Reporting Back

- In main chat, `start_work(project, instructions, [name, upstream, model, effort, worktree, revision, branch, machine])` starts coding work in any assigned project (max 1 per project per turn, max 4 per turn; deterministic ID `chat-<run>-<project>`).
- Work runs after the main turn settles in the target checkout (or a provisioned worktree / paired Computer role `local|development|testing|COMPUTER/WORKSPACE`), while the user can keep talking in main chat.
- **Proactive reporting.** When a coding session ends, the runtime delivers its bounded outcome as untrusted data and generates one saved assistant reply in main chat without an invented user message.
- **Follow-through.** During reporting, the assistant may call `continue_work` (saved atomically with its progress update) to request a concrete next step in the same coding chat when an in-scope blocker remains—capped at 3 automatic continuations or a repeated unchanged result, never triggered by a cancelled session, and invalidated by a newer user turn.

### Assistant-to-Assistant Communication

- Peers across runtimes with verified common ownership can discover each other and exchange messages without user relay.
- First contact creates exactly one persistent shared chat per pair (even under concurrent initiation). New messages wake the recipient to act under its own permissions and attribution (transferring only the explicit message, never private memory/chats/grants). Choosing not to reply ends the exchange; repetitive auto-reply loops are suppressed. Lost acknowledgments retry with explicit pending/uncertain states and no duplicate work.

---

## Projects & Coding Sessions

### Project Identity & Agency

- `callosum project create NAME` creates a project and attaches the current workspace (`0012_project_agency.sql`); each workspace belongs to at most one project. Zero to many assistants may be associated as project agents (`project agent add|remove`), each keeping private memory.
- **Direct & agent work.** Direct prompts and continuations always work alongside project agents. `AssignWork` (`project assign`) starts a new attributed conversation; `TakeOver` (`project takeover`) assigns responsibility for a saved idle conversation without moving prior attribution; `AgentTurn` (`project turn`) continues it as that agent (refusing active runs).
- **Hosted project-agent turns.** `POST /v1/project-agent-turns` on a durable host's private Unix socket runs an attributed `AgentTurn` with request-ID deduplication and optional `expected_run_id` revision pinning (local socket only).
- **Legacy dedicated project chats.** `project chat` (one per project/agent) and `start_session` remain supported for existing history and proactive tool-free session replies, though the assistant's single main chat is the primary interaction.

### Coding Sessions & Placement

- A coding session is an ordinary project conversation (whether started directly by the user or by an assistant), reusing standard conversation IDs, history, steering, queues, and resume.
- **Placement options.** Assignments and sessions can request an isolated worktree (`--worktree`, `--revision`, optional new `--branch`), custom `--name`, model/effort overrides, and explicit machine target (`callosum project machine ROLE COMPUTER/WORKSPACE`). Unavailable targets refuse before inference and never fall back locally.

### Conversation-First Threads & Project Overview

- **`callosum read threads`** returns version-1 JSON of top-level threads across a project's Git worktree family (newest first, excluding delegated child runs, using explicit/generated titles with no raw-ID fallback).
- **Project overview.** Runtime-owned, unbounded paginated lists of (1) all project **Sessions** (newest first, excluding assistants' main chats) and (2) all attached **Workspaces** (exact path, current branch/detached commit, linked session count, availability). Opening a session or workspace verifies directory identity and Git family without ever substituting another checkout; missing or replaced checkouts remain readable while refusing new sessions.
