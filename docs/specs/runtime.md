# Runtime: Execution, Live Control, Configuration & Automation

Covers model inference, the agent loop, observability, recovery, live control (steering, queues, side chats, delegation, interactive questions), configuration, models, guidance, skills, automation, background jobs, and external triggers.

---

## Model Inference & Agent Loop

- **One owner, one loop.** The headless runtime (`internal/runtime`) owns every execution, never a client or provider. Each run gets a run ID and cancellation context before any blocking preparation.
- **Inference boundary.** One logical prompt sends at most one upstream dispatch through a provider-neutral streaming boundary (Soma). Only Soma's pre-dispatch retries apply; Callosum never retries, falls back, or replays. Credentials come from the environment or a Soma connection, never CLI arguments. HTTPS is required except on loopback; redirects never carry credentials.
- **Streaming & outcomes.** Text streams in order before completion and is never duplicated on finish. Keepalives, reasoning, and tool payloads are not answer text. Every started run ends in one terminal outcome: `completed`, `incomplete` (output limit), `cancelled`, or `failed`. Partial text remains visible on non-success and is marked incomplete.
- **Tool execution.** Every agent run is offered all [local tools](storage-and-tools.md#local-tools) without grants or approval prompts ([ADR 0011](../adr/0011-trusted-agents.md)). Only a structurally valid, completed assistant reply authorizes tool dispatch—never deltas, truncated replies, or malformed/duplicate call IDs. Calls execute serially in reply order, rechecking cancellation between operations. Unknown tools, invalid arguments, and known tool failures return one bounded, attributable error result per call; unknown effects stop the loop.
- **Ephemeral mode.** `--ephemeral` runs the same loop live but creates or touches no database, conversation, run history, or persistent diagnostics. Ephemeral mode does not govern remote provider retention.

### Observability

- **Correlated trace.** Before first dispatch, assign a run ID and correlate trigger, run state (`preparing`, `requesting`, `waiting`, `streaming`, `running`, `stopping`, terminal), model attempts, tool decisions/operations, parent/child delegation links, and recovery dispositions—inspectable offline by run ID without parsing transcripts.
- **Privacy.** Default diagnostics use allowlisted metadata and safe error categories only: never raw prompts, replies, tool arguments/results, headers, credentials, or raw provider error bodies.
- **Measurements.** Record dispatch-to-end and dispatch-to-first-text-token latency, finish reason, and provider-reported input/output/cache usage per attempt. Keep missing usage distinct from zero. Never present zero cost as proof of a free request.

### Budgets & Long Checks

| Limit | Default | Range | Set by |
| --- | --- | --- | --- |
| Model requests (root / child / tree) | unlimited | positive int | `--max-requests` (root only) |
| Tool calls (root / child / tree) | unlimited | positive int | `--max-calls` (root only) |
| Tool calls per reply | remaining run budget | — | `--max-calls` |
| Tool result size | 64 KiB | fixed | head + tail with omission marker |
| Shell command timeout | 30 s | 1–1800 s | `timeout_seconds` |
| Run & delegation tree deadline | none | positive duration | `--timeout` |
| Running status heartbeat | 30 s | fixed | stderr `phase=running elapsed=…` |

- Refusals for exhausted budgets happen before dispatching an unusable batch.
- Long foreground shell commands hold the shared workspace lock, run in their own guarded process group, and are reaped on timeout, cancellation, or owner death.

---

## Recovery & Durability

- **Atomic durable facts.** Committed in single SQLite transactions (`WAL`, `synchronous=FULL`) before acting: accepted input (deduplicated by client request ID), completed assistant reply, operation intent (tool, argument SHA-256, attempt 1), operation settlement/confirmation, accepted cancellation, and terminal outcome. Streaming fragments are never persisted.
- **Commit failure & poisoned store.** If an intent commit fails, nothing is dispatched. If a later commit fails, admit no further work, poison the store for that process, and report affected operations as `unknown`.
- **Owner locks & liveness.** The owning process holds the conversation's OS advisory lock for the whole run. Concurrent processes never classify or take over a live run.
- **Reopen classification** (derived solely from persisted facts):
  - `confirmed` — settled with a known effect.
  - `unknown` — intent recorded without settlement, settled as unknown, or cancelled while the handler ran ("may already have happened").
  - `not_started` — proposed in a committed reply with no intent, or cancelled before dispatch.
  - `refused` — rejected before dispatch (or legacy pre-ADR-0011 denied).
  - Unfinished dead runs are recorded as `stopped` (if cancellation was committed) or `interrupted` (otherwise).
- **Idempotent, fail-closed, no replay.** The next durable work invocation records recovery decisions once per dead unfinished run and reports them; inspection never records recovery. Corrupt or unsupported-version runs fail closed without blocking other conversations. Callosum never auto-resumes or replays any operation; continuation always requires an explicit new prompt.

---

## Live Control

### Side Questions & Contextual Follow-ups

- **`ask RUN_ID "question"`** probes the primary run's owner lock without waiting and starts an independent, text-only durable run in a new conversation (`side_of=RUN_ID`, `side_kind=question`, shared agent ID, no tools, no primary context).
- **Contextual follow-up (`resume CONV "msg"` while live, or `/side QUESTION`)** starts a text-only side conversation (`side_kind=follow_up`) seeded with a bounded (32 KiB) payload-free snapshot of the primary's earlier turns, objective, steering, and operation metadata (never tool payloads, file contents, or live reply text). Multi-turn side chats rebuild the same snapshot and never touch the primary's lock or history.

### Explicit Steering

- **`steer RUN_ID "message"`** (max 16 KiB) records `pending` steering for a live run in the same workspace via SQLite (no IPC required; idle parents also poll every 250 ms).
- Pending steering is delivered in acceptance order on the next model request and marked `delivered` atomically with that request.
- **Stale reply protection:** pending steering blocks new tool intents in the current batch (`not_started`) and prevents a final reply from completing the run until steering is delivered. Steering never alters tools, model, or budgets.

### Durable Message Queue

- Clients can queue messages against a live run (idempotent per request ID, max 16 KiB, no skills/attachments in queue).
- Queued messages run strictly in acceptance order when the awaited run **completes**; acceptance and transition from `queued` to `started` commit in one transaction.
- Any non-success outcome (`cancelled`, `failed`, `interrupted`, limit) **holds** the queue with a reason until the user explicitly chooses **Send now** or **Discard**. Queued messages can be edited or discarded only while still queued, and block [workspace cleanup](hosting-and-computers.md#automatic-workspace-cleanup).

### Delegation & Session Authority

- **Autonomous, bounded tree.** Every durable root agent run offers `delegate(brief, allow_delegation?)` and `delegation_result`. Children are full trusted agents sharing the root's workspace handle and deadline, each with a fresh run ID and conversation seeded only by the brief. Only a child explicitly granted `allow_delegation` (a **lead**) may spawn **workers** (one nested level; grandchildren cannot delegate). Shared tree limits: at most 4 unsettled and 8 admitted descendants.
- **Automatic notification, no polling.** No wait/join/poll tool is exposed. Child completion records a deduplicated notification for the direct parent; an idle parent yields with zero model requests and wakes on delivery or steering. Parent cancellation or failure cascades to unfinished descendants; on early parent completion at a request limit, the owner drains outstanding descendants until the original deadline.
- **Shell isolation from orchestration.** Ordinary agent shells must not act as a second orchestration path; runtime state and control access are protected without disabling ordinary build/test commands ([ADR 0018](../adr/0018-session-authority.md)).

### Interactive Questions (`ask_user`)

- Assistant chats, project chats, and opt-in local runs (`--questions` / public client opt-in) can pause a tool call on `ask_user` to present options (with optional unpreselected recommendation and side-by-side plain-text previews) or accept custom text.
- Questions are stored before display and resolved atomically at most once; competing clients cannot both answer. Project work routes questions back to its originating chat. Interrupting, timing out, or losing the owner closes waiting questions without replay.

---

## Configuration, Models, Guidance & Skills

### Settings & Precedence

Resolved independently per key, highest first:

1. **Request** (`--upstream`, `--model`, `--effort`, or API `Request.Model`)
2. **Soma connection** (`$CALLOSUM_HOME/soma.json`, supplies endpoint + token together and chosen upstream/model/effort)
3. **Environment** (`SOMA_URL`, `SOMA_UPSTREAM`, `SOMA_MODEL`, `CALLOSUM_EFFORT`, `SOMA_TOKEN`)
4. **Project file** (`.callosum/config.toml` in workspace root — **allow-listed to `model` and `effort` only**)
5. **User file** (`$CALLOSUM_HOME/config.toml` — `endpoint`, `upstream`, `model`, `effort`, `shell_pass_env`)
6. **Soma account preferences** (`GET /v1/preferences`, cached in `soma-account.json`, 3 s wait)
7. **Built-in default** (`effort = default`; endpoint/upstream/model/token required)

- Config files are flat TOML, ≤ 64 KiB, regular files only (no symlinks). Unknown keys or invalid values refuse the file (exit 2) without quoting contents.
- **`callosum config`** prints effective settings and sources offline (tokens shown only as `set`/`unset`; endpoints with userinfo/query/fragment redacted).
- **Effort validation.** Valid values: `default`, `off`, `minimal`, `low`, `medium`, `high`, `xhigh`. Non-`default` effort queries Soma's `/v1/info` catalog before acceptance (10 s / 4 MiB bound, uncached) and fails closed if unsupported.
- **Model switching & discovery.** Continuing a conversation inherits its latest main turn's upstream, model, and effort unless explicitly overridden; earlier runs keep their recorded targets. `callosum models --json`, host bridge `models`, and the main assistant tool `discover_models` query Soma's `/v1/upstreams` and `/v1/info`, returning version 1 JSON with partial-failure reporting.

### Delegated Soma Enrollment *(Proposed)*

- Tracks [#21](https://github.com/cheetahbyte/project-callosum/issues/21) and [ADR 0016](../adr/0016-soma-enrollment.md). Lets an authorized personal device approve a newly paired personal runtime (or ephemeral job runtime, [#22](https://github.com/cheetahbyte/project-callosum/issues/22)) for inference-only Soma access without re-signing in or exposing bearer tokens/authority keys. Pairing a Computer or Client never grants model access automatically. Revocation cuts off new requests without affecting sibling runtimes.

### Project & Base Guidance

- Every agent run (not `ask`, follow-ups, or delegated children) receives a short base Callosum system prompt (with local workspace path, platform, and Git branch for local runs) plus workspace-root `AGENTS.md` if present.
- `AGENTS.md` is read through `os.Root` (non-blocking regular file, ≤ 32 KiB UTF-8 without NUL; oversize files are skipped whole, never cut) and wrapped in `<project_guidance path="AGENTS.md">` with an untrusted preamble and neutralized closing tags. It counts toward `--max-context-bytes` and is never persisted in transcripts or diagnostics.

### Skills

- **Roots & precedence.** `~/.agents/skills/NAME/SKILL.md` (user, symlinks allowed) and `.agents/skills/NAME/SKILL.md` (project, workspace-contained via `os.Root`). User root wins collisions (even if broken). Valid `NAME`: 1–64 lowercase ASCII/digits/single hyphens matching frontmatter `name`, with non-empty `description`, regular file ≤ 32 KiB.
- **Direct runs:** explicit activation only via `--skill NAME` (up to 4 per run; `callosum skills` lists offline). Bodies are placed in the untrusted system prompt after guidance, never replayed on continuation, and never execute bundled scripts.
- **Assistant runs:** automatically receive a bounded skill index (≤ 100 skills, 300-byte descriptions) and a `load_skill` tool returning untrusted text on demand ([Assistants](assistants-and-projects.md#skills)).

---

## Automation, Background Jobs & External Triggers

### Scheduled One-Shot Commands

- `callosum automation run --request-id ID --at RFC3339 --start-within D --timeout D --cwd DIR -- /abs/exe [args...]`
- Requires a living foreground owner holding an OS lock; no daemon or model. Launches the exact absolute executable directly (closed stdin, empty environment) only within `[at, at + start-within)`. Past deadline records `missed`; a reserved workspace or changed bindings refuse without retry; owner death before intent is `not_started`, after intent is `unknown`.

### Background Jobs

- **Embeddable manager (`internal/jobs`).** Deterministic commands (no shell expansion, closed stdin, owner env minus `SOMA_TOKEN` and `CALLOSUM_*`) supervised by a living owner (`Close` or owner death kills the guarded process group).
- **Sharing.** Works beside agent runs and other jobs in the same workspace. Holds the shared workspace lock from acceptance to settlement, so cleanup cannot remove the checkout.
- **Storage & output.** Metadata in SQLite (`0008_jobs.sql`); combined stdout/stderr in plaintext under `DATA/jobs/ID` capped to 768 KiB (first + two latest 256 KiB segments). Owner death leaves state `unknown` with no exit code.
- **Host-owned jobs.** On a durable host's private Unix socket: `POST /v1/jobs` (with idempotent request ID committed with acceptance), `GET /v1/jobs` (newest first, optional `detail=true`), `GET /v1/jobs/{id}`, `GET /v1/jobs/{id}/output`, and `POST /v1/jobs/{id}/stop`. Jobs outlive client connections; local socket only.

### Agent Background Commands *(Proposed, implemented)*

- Opt-in (`background`) for ordinary local starts/queued messages (not read-only, subagents, assistants, or paired clients). Offers `start_command`, `command_output`, and `stop_command` (max 8 per host, 30 m default / 24 h max timeout).
- Takes no workspace lock and outlives its run/cancellation. Uses the shell tool's launcher, environment policy, and exact-value secret redaction on returned/notified output.
- **Completion notification:** on exit or timeout (not explicit stop), delivers the last 4 KiB of output to the conversation—either into the live run's next model request or queued as the next turn if the last turn completed (marked `notification`, distinct from user steering).

### External Triggers

- Routes normalized events (`source`, `kind`, `subject`, `dedupe_key`, optional link, bounded summary) to an active [assistant responsibility](assistants-and-projects.md#responsibilities--schedules) via `assistant on-event --source ci|job --kind build.failed [--subject TEXT] RESPONSIBILITY_ID`.
- **Sources:** (1) opt-in generic **webhook** HTTP listener with per-source HMAC-SHA256 signature over timestamp + raw body (5-minute replay window); (2) failing **host-owned build jobs** (nonzero exit).
- **Dispatch & dedupe.** Matching calls `Runtime.Trigger` with a deterministic trigger ID derived from rule + source + dedupe key; event content is quoted as untrusted data. Admitted events deduplicate redeliveries (`duplicate`); workspaces reserved by cleanup or a transfer record without a run so a later redelivery may start it. `assistant events` inspects recent dispositions offline.

---

## Proof for Finished Work *(Proposed — on hold)*

- Tracks [#19](https://github.com/cheetahbyte/project-callosum/issues/19). Lets a coding run declare the spec file and shell commands/tests proving each acceptance case.
- The runtime hashes the Git checkout (`HEAD` + unignored working-tree changes) before each shell command, marks checks `passed`, `failed`, `stale` (if any file changed since), or `unknown`, and surfaces spec edits if acceptance cases changed.
- In shadow mode, an opt-in model decider scores whether evidence covers each case without blocking or modifying work, calibrated against user Done/Not-done marks before leaving shadow mode.
