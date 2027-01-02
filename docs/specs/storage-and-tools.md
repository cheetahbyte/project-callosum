# Storage, Context, Tools & Integrations

Covers durable SQLite storage, conversations, connected work history, continuation, context management, the feedback journal, local tools, Code Mode, MCP servers, and file attachments.

---

## Durable Storage, Conversations & Work History

### Local Storage

- Single private SQLite database (`modernc.org/sqlite`, `WAL`, `synchronous=FULL`, foreign keys enforced) in `$CALLOSUM_HOME` (default `~/.callosum`), independent of the working directory.
- Explicit forward-only versioned migrations (including reconciliation of the shared v8–v10 sequence `0008_jobs`, `0009_code_mode`, `0010_context_masks`; divergent schemas fail closed with `ErrDiverged`). Newer unsupported schemas or corrupt files fail visibly without reset.
- Never hold a SQLite transaction across inference, user input, or tool execution. Storage errors never fall back to ephemeral mode. Help, usage errors, and `--ephemeral` runs never create or open storage.

### Durable Conversations

- Normal prompts commit the conversation, user message, and originating run together before dispatch.
- `callosum resume` lists recent conversations for the current canonical workspace; `callosum resume ID` prints the transcript offline; `callosum resume ID "follow-up"` starts a new agent run linked via `follows=`.
- Concurrent continuation of the same conversation is refused while live (or routed as a [contextual follow-up](runtime.md#side-questions--contextual-follow-ups)).

### Connected Work History

- Every record carries a 128-bit ID and per-run sequence number: **Run** (initiator, agent, instance, computer, workspace, provider/upstream/model, state, immutable terminal outcome), **Model request** (attempt, upstream outcome, finish reason, usage), **Tool operation** (call ID, tool, dispatch decision, outcome, effect: `none`, `confirmed`, `unknown`, `untracked`), and **Workspace change** (relative path, create/replace, before/after SHA-256 and size).
- **No payloads in operational history.** Prompts and final answers live in the conversation transcript; tool arguments and results are stored transcript-side only with `--retain-context`. Operational tables never store prompts, answers, tool arguments/results, file contents, shell commands/output, headers, or credentials.
- `callosum history RUN_ID` and `callosum history --path PATH` inspect records offline in sequence order, showing legacy pre-ADR-0011 grants where present without mutating state.

### Feedback Journal

- Every agent run (including delegated workers) offers `report_feedback(problem, kind?, workaround?, suggestion?)` (`kind`: `agent` default or `user`).
- Appends to a runtime-wide SQLite journal linked to conversation, run, root run, workspace, and assistant. Ephemeral runs return `not recorded: ephemeral run` and write nothing.
- Never triggers inference, notifications, memory writes, or context injection. `callosum read feedback` lists entries newest first as versioned JSON.

---

## Continuation & Context Management

### Context Reconstruction

- Rebuilds every earlier turn in order without re-running any tool or request. Retained turns include replies, tool calls, and paired results; unretained turns use the answer plus a labeled metadata summary of calls. Non-completed turns carry a Callosum ending note.
- **Tool-call pairing.** Every retained tool call gets exactly one result in call order within its originating reply. Missing results receive explicit markers (`cancelled`, `rejected`, or `unknown` with verify-before-retry warning). Aborted replies authorize no calls.
- **Background notification origin.** Queued background notifications retain their origin after restart and are labeled as notifications (not user prompts) in saved turns and handoff records.
- **Byte cap.** `--max-context-bytes` (1–4,194,304; default 750,000 for million-token Claude models, else 262,144) bounds rebuilt context + prompt + labeled guidance/skills.

### Automatic Context Masking & Recall

- **Pressure-only.** While context fits within the cap, requests are untouched and `context_recall` is not offered (experiments showed eager compaction costs 74–157% more on warm-cached upstreams).
- **Batch masking.** When context exceeds the cap, Callosum masks eligible older tool results (≥ 2,048 bytes, already answered) oldest-first until context drops to ≤ 75% of the cap, replacing each with a one-line summary + stable operation-ID handle. If the newest unanswered batch still exceeds the cap, eligible payloads in it are masked down to the cap; if still over, answered batches are summarized in-run while preserving unknown-effect batches, or the run fails with an explicit limit error.
- **Immutable & permanent.** Masks are recorded as events (`0010_context_masks.sql`) without modifying stored results; once masked, a result stays masked across restarts for prefix stability. Prompts, steering, guidance, handoff records, and unknown/refused/not-started markers are never masked.
- **`context_recall(handle, offset?)`** returns bounded raw pages (≤ 16 KiB on UTF-8 boundaries) of a result masked in the calling run's own conversation. Offered whenever a mask exists (including in text-only durable runs).

### Headroom, Handoff & Explicit Checkpoints

- **`callosum resume --context ID`** reports offline context bytes, cap, headroom, per-turn mode/mask/unknown counts, and whether masking suffices or a handoff is needed.
- **`callosum handoff ID "prompt"`** starts a new durable conversation (`handoff_of=ID`) seeded with a deterministic, model-free handoff record (all prompts, delivered steering, quoted prior handoff records, tool metadata/unknown warnings, and latest answer verbatim; omits earlier answers and tool payloads). Source conversation is unchanged.
- **Explicit context checkpoints (manual compaction).** A user-requested compaction saves a smaller model-written summary through the latest settled turn; future requests use the checkpoint plus newer turns while keeping original history readable. Refuses concurrent work, preserves unknown-effect warnings, never replays calls, and leaves prior context intact on failure/cancellation.

---

## Local Tools & Code Mode

### Local Tools

- **Filesystem (workspace-contained via `os.Root`, relative paths only):**
  - `list`, `read` (paged UTF-8), `find` (glob/substring), `grep` (RE2). `find`/`grep` run in-process, skip VCS/dependency dirs, binary files, and files > 4 MiB, and stop at 10 s / 50,000 entries / 64 MiB (`incomplete`).
  - `write` (create or revision-checked replace) and `edit` (exact unique replacement with observed revision). Refuse stale revisions or ambiguous edits.
- **Shell (`shell(command, cwd?, timeout_seconds?)`):** foreground command as the OS user with closed stdin, login-shell environment overridden by process env (minus `SOMA_TOKEN`, `CALLOSUM_*`, and credential-named variables such as `*_TOKEN*`, `*_SECRET*`, `*_KEY`, `*_PASSWORD*`, `*_AUTH*` except `SSH_AUTH_SOCK`, unless opted in via user-config `shell_pass_env`), guarded process group reaped on timeout/cancellation/owner death. Exact occurrences of `SOMA_TOKEN` and withheld credential values (≥ 8 bytes) are replaced with `[redacted]` before returning output to the model or saving ([ADR 0029](../adr/0029-agent-shell-environment.md)). **Not an OS sandbox.**
- **Workspace lock.** Agent runs and background jobs share a workspace, in any number and from any process. Worktree cleanup and received transfers need it alone: they are refused while anything works there, and new work is refused (`ErrWorkspaceBusy`) for the moment they hold it. Delegated children share their root's handle; side questions, follow-ups, and steering take no lock. Shell and Git commands from different agents are not coordinated.

### Code Mode (`code(script)`)

- **Always offered** in every agent run (never in text-only runs) alongside ordinary tools. Executes a Starlark script (≤ 32 KiB) in a short-lived **worker subprocess** (`CALLOSUM_CODE_WORKER`) with fixed bounds: 10M steps, 30 s compute time (excluding nested tool time), 128 MiB memory (sampled every 1 ms + Linux `RLIMIT_AS`/`RLIMIT_DATA`), 56 KiB printed output, 4 KiB failure text, 64 KiB per nested call/result.
- **Capabilities.** `json`, `print`, `tools.{list,read,find,grep,write,edit,shell}`, `tools.mcp_call`, `ALL_TOOLS`, `describe_tool`, `describe_namespace`, `search_tools`, `parallel([...])` (up to 4 overlapping workspace reads; writes/edits/shell/MCP are serial barriers), and durable per-conversation `store(key, val)` / `load_value(key)` (128 keys, 64 KiB each, `0043_code_values.sql`; run-scoped for ephemeral). No recursion, `load`, delegation, or nested `code`.
- **Accounting & history.** `code` counts as 1 top-level tool call; nested calls have no count limit, emit parent-linked progress events, and record nested intents/settlements under `operations.parent_id`. Only printed output enters model context and retained history. Steering or cancellation stops further nested dispatch; an interrupted script recovers as one unknown `code` operation.

---

## MCP Servers & Integrations

### Per-Run MCP (`--mcp-server FILE`)

- Explicit absolute JSON definition outside the workspace (regular file ≤ 64 KiB, owner-only, not group/world writable). Supports **stdio** (`command`, optional `cwd`, `env`, `pass_env`) or **Streamable HTTP** (`url` HTTPS or loopback, optional `headers`, no redirects). Unknown fields and legacy `tools` allowlists are refused; the server alone enforces its own permissions.
- **Isolation & lifecycle.** Lazy launch on first `mcp_list` or `mcp_call`. Stdio runs in a guarded process group with only `PATH` + `env` + `pass_env` and a private temp `cwd` by default. MCP protocol `2025-06-18`; server requests other than `ping` are refused.
- **Bounds & unknown effects.** `mcp_list` pages within 40 KiB (≤ 256 tools, 10 pages); call output capped at 48 KiB (64 KiB total tool result). Server text is untrusted. Any sent call without a clear answer settles as `unknown`, stops the server for the rest of the run (no replay), and marks later calls `unavailable`.

### Persistent Assistant Integrations

- Register stdio or HTTP MCP servers per runtime (stored privately at mode 0600, deleted on removal) and assign independently per assistant (`0024`). Explicit **Test** discovers tools without starting a chat. Assigned servers attach lazily on each tool-capable assistant turn and reject modified/unsafe definitions before execution.

### Axon MCP Compatibility *(Accepted)*

- For local Axon sessions backed by Callosum (`StartRequest.AxonMCP`), reuse `~/.agents/mcp.json` and the Axon home's `mcp.json` by reference, preserving Axon OAuth matching/refresh and full paginated discovery across > 40 KiB catalogs. Refused for paired clients, remote computers, ephemeral/read-only turns, side chats, subagents, or mixed server sources.

---

## Attachments & Reply Files

### Prompt Attachments (`--attach FILE`)

- Up to 10 regular non-empty files (≤ 20 MB each) per message, copied before acceptance into `attachments/<sha256>/<name>` (0700/0600) and recorded with the run (`0030`).
- PNG/JPEG/GIF/WebP ≤ 5 MB (by content) are sent as model images (6 KiB context budget each); all files are listed by stored path as untrusted material. Replayed on later turns. Refused on ephemeral runs, side questions, live follow-ups, assignments, and hosted project-agent turns. Paired clients upload bytes over the authenticated host API and fetch saved copies by assistant/run/index.

### Reply Files

- Agents in saved chats can publish workspace-relative files (`attach_file({"path": "..."})`, or with `computer` + `workspace` on a paired Computer advertising `fs.file`) or screenshots from the same run (`attach_file({"screenshot": "OP_ID"})`).
- Stored separately from prompt inputs under the owning runtime (same 10 × 20 MiB limit); the model receives only a receipt. `read conversation` returns `outputs`; `GET /v1/threads/{id}/runs/{run}/files/{index}` serves copies to authorized clients. Never falls back to local files if a Computer disconnects.
