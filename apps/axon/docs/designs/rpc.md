Describes the RPC contract as built. Change it in the same commit as the behavior.

# Axon RPC

`axon rpc stdio` and its shorthand `axon rpc` use the same JSON Lines protocol. Put `stdio` before any flags. Each process opens one root session after `hello`. It takes `--model`, `--effort`, `--ro` (including `--ro=false`), and `--resume`, with no positional prompt. `--resume` takes an ID, a log path, or `last`: the most recently modified root session for the launch directory. A resumed session uses its saved working directory if available. A new session ID cannot be resumed until the log exists. Startup prepares the session and runs SessionStart hooks where configured. It does not replay history.

## Interfaces and data

### Framing and version

- Use JSON Lines (JSONL) on stdin and stdout; drain stdout and stderr while sending requests. Stderr carries diagnostics. Only trusted clients may control the streams. Read-only mode is not a sandbox.
- Send one UTF-8 JSON object per line, terminated by LF. CRLF is accepted. The limit is 64 MiB before LF. Empty lines, partial lines at end of input (EOF), invalid JSON or UTF-8, duplicate object keys, and oversized lines are fatal.
- Send `hello` first and wait for its reply. The only version is `1`. Startup events can precede the reply. A malformed handshake or unsupported version fails before the session opens.
- Requests contain exactly `id`, `method`, and `params`. Use strictly increasing positive integer IDs up to `2^53 - 1`. An invalid envelope with a valid new ID still consumes that ID. The server dispatches in input order. Each reply echoes `id` and contains `result` or `error`; notifications can interleave with replies.
- Use exact, case-sensitive parameter names. Send `{}` for no parameters. Omit optional fields rather than sending `null`, except that opaque `data` and `metadata` allow JSON null. Ignore unknown output fields. Ignore event kinds you do not know. Server-generated IDs are opaque and scoped by kind; only saved entry IDs survive resume.
- The ordered output queue allows 256 frames and 64 MiB including LF and the in-flight frame. Overflow, encoding or write failure, or 30 seconds without write progress on a pipe fails the connection. No deadline runs while the queue is empty.
- `shutdown`, EOF, signals, and transport failure stop dispatch, cancel work and waits, and close the session. Pending work unwinds before cleanup; explicit `shutdown` replies after cleanup. EOF does not finish the run. Exit status is `0` for clean shutdown or EOF, `1` for startup or fatal connection errors, `2` for invalid command usage, and `128 + signal number` for interrupt, hangup, or termination. Operation failures are not process exit statuses.

### Requests and success responses

Examples show `params` and `result` inside their respective envelopes. For example:

```jsonl
{"id":1,"method":"hello","params":{"version":1}}
{"id":1,"result":{"version":1,"state":{"session_id":"s1","cwd":"/work/demo","model":"demo/m1","thinking":"medium","levels":["off","medium"],"read_only":false,"usage":{"input":0,"output":0,"cache_read":0,"cache_write":0,"reasoning":0,"cost":0},"running":false,"operation_id":null,"interrupted":false,"live":null,"settled":null,"pending_questions":[]},"warnings":[]}}
```

| Method | Parameters and example | Result fields |
|---|---|---|
| `hello` | `version`; optional `config`. `{"version":1}` | `version`, `state`, `warnings` (array of strings), `commands` (slash command catalog) |
| `state` | `{}` | Snapshot as in `hello.result.state` |
| `models` | `{}` | `models` (array of model names), `details` (by model name) |
| `prompt` | Optional `text`, `images`, `key`, `metadata`; requires nonblank text or an image. `{"text":"Summarize the changes.","key":"msg-42"}` | `operation_id` |
| `steer` | `operation_id`; optional `text`, `images`, `key`, `metadata`; requires nonblank text or an image. `{"operation_id":"op1","text":"Keep it brief."}` | `{}` |
| `follow_up` | Same as `steer`. `{"operation_id":"op1","text":"Add a caption."}` | `{}` |
| `append_entry` | `kind`; optional `data`, `text`, `images`, `key`. `{"kind":"job_report","data":{"job":7},"text":"Job 7 finished."}` | `entry_id` when idle; `operation_id` when queued |
| `take_queued` | `{"operation_id":"op1"}` | `request_ids`, `texts`, `images` |
| `continue` | `{}` | `operation_id` |
| `abort` | `{"operation_id":"op1"}` | `{}` |
| `compact` | Optional `instructions`. `{"instructions":"Keep open decisions."}` | `operation_id` |
| `set_model` | `{"model":"demo/m2"}` (`provider/model`) | `model`, `thinking`, `levels` |
| `set_thinking` | `{"thinking":"off"}` (a current model level) | `thinking` |
| `set_read_only` | `{"read_only":true}` | `read_only` |
| `answer` | `question_id` and either `selected` or `text`. `{"question_id":"q1","selected":[0]}` | `question_id`, `reason`, `duplicate` |
| `dismiss` | `{"question_id":"q1"}` | Same as `answer` |
| `back` | `question_id`; optional draft `selected` and `text`. `{"question_id":"q2","text":"Draft"}` | Same as `answer` |
| `preview_result` | `request_id`; optional `url`, `error`. `{"request_id":"p1","url":"http://localhost:8080"}` | `{}` |
| `history_page` | Optional `max_bytes` and at most one cursor: `before_id`, `after_id`, `before`, `after`. `{"before_id":"ENTRY_ID","max_bytes":65536}` | `entries`, `start`, `has_more`, `end` for a byte cursor or none |
| `tool_result` | Nonempty `call_id`. `{"call_id":"t1"}` | `call` (tool-call block or null), `message` (saved tool result) |
| `aside` | Nonblank `question`. `{"question":"What is a goroutine?"}` | `aside_id` |
| `aside_cancel` | `{"aside_id":"a1"}` | `{}` |
| `shutdown` | `{}` | `{}` |

- `state` reports the effective directory and settings for future requests, not the settings of an in-flight model request. `running` is true exactly when `operation_id` is non-null. `usage` totals `input`, `output`, `cache_read`, `cache_write`, and `reasoning` tokens, plus `cost` in USD; `input` excludes cached tokens. Usage includes recorded summaries and subagent usage where tracked.
- `models` uses the session catalog without refreshing it. Enabled models appear first. Each `details` entry has `thinking_levels`, `image_input` (boolean), and `context_window` in tokens. Model and thinking changes affect future request snapshots. Read-only changes affect later tool authorization, not executing calls. Axon records model changes when used and read-only changes immediately if the log exists.
- Image input is `{"name":"pixel.gif","data":"R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7"}`. Supply a nonblank display name and standard padded base64 without line breaks. Axon validates PNG, JPEG, GIF, or WebP and stores the bytes before accepting the input. Maximum: eight images per request within the frame limit, with no separate per-image size limit.
- `prompt`, `steer`, and `follow_up` expand templates and skills in developer sessions, without interpreting terminal commands. Unknown skills remain literal and emit notices. Each input `text` and compaction `instructions` is limited to 1 MiB. `steer` and `follow_up` validate and store images like `prompt`, before the reply; `delivered` carries the stored image blocks and their `display_images`. A queued input keeps only the blob references and display metadata, not the decoded bytes.

### Slash command completion

Read `result.commands` from `hello` once per connection. Older hosts omit this array. Each entry describes a completion:

```json
{"name":"compact","description":"Compact the conversation, optionally with instructions","kind":"builtin","args":"optional"}
```

Prefix `name` with `/`. Offer all entries at the start of a message. Elsewhere, offer only `skill` entries, such as `/skill:audit`.

**Tab** inserts the selection. Append a space unless `args` is `none`. **Enter** also runs the command for `none` or `optional`. For `complete`, leave the editor open.

Send `template` and `skill` entries as prompt text for server expansion. Handle `builtin` entries in the client. Use `models` and `set_model` for `/model`, `set_thinking` for `/effort`, `set_read_only` for `/ro`, and `compact` for `/compact`. Disconnect the client for `/detach` or `/quit`. Hide unsupported built-ins instead of sending them as prompts.

### Root operations and queued input

One root operation runs at a time: `prompt`, `continuation`, `check`, or `compact`. The scheduler can start continuations or checks after successful work or a background or subagent wake. It does not poll. After failure or abort, a new wake or successful manual operation can drive scheduling. Detached jobs and children can outlive root work.

- Only `prompt` and `continuation` accept queued input. Steering enters at the next eligible drain, before follow-ups. A request already past the drain does not take new steering. The limit is 32 pending client inputs per operation, including queued appended entries.
- On success, the worker recovers inputs that arrived after the last drain. It saves appended entries at the head, runs the next user input under the same operation, and requeues the rest in order. On failure or abort, undelivered client inputs are removed and their IDs reported. Internal notifications stay queued.
- `take_queued` removes queued user inputs, including appended entries, in steering-then-follow-up order. `texts` contains their display text (model text if display text is empty), which is empty for an image-only input. `images` is parallel to `texts`: each element lists that input's images as `name`, `mime`, `width`, and `height`, without data. `request_ids` contains only nonzero request IDs. Return empty arrays when none remain. It leaves injected notifications alone and releases the returned inputs' keys; they do not appear in settlement's undelivered IDs. Axon does not return image data, so a client that restores taken input must keep its original images locally; an image-only entry has an empty text and a nonempty `images` element.
- `queued_snapshot` lists queued user inputs as `items` with `text`, optional `follow_up`, and optional `images` in the same metadata form.
- `abort` requests cancellation, and is repeatable while the same operation is active. It does not undo side effects or stop detached jobs or children. The operation stays active until cleanup finishes.

### Questions

- Root tool questions and completion-gate approvals emit `question`. Each `choices` entry has `label` and `description`; free text is allowed even with no choices. `selected` must contain strictly ascending zero-based choice indexes, exactly one unless `multi` is true. `text` must be nonblank and at most 1 MiB. Rejection leaves the question open.
- A question sequence adds 1-based `step` and `steps`. `back:true` is present when an earlier question is available. `previous` contains a prior or draft reply as available: optional `selected`, `text`, and `notes` (choice indexes as keys). `back` requires `back:true`; it can retain nonblank or blank draft text up to 1 MiB and valid selections if present. A draft can contain both fields or neither.
- The first resolution returns `duplicate:false` before emitting `question_closed`. A matching retry with a new request ID returns `duplicate:true` without a second closure. A conflicting or unknown resolution returns `stale_question` with `error.reason` (`answered`, `dismissed`, `back`, `cancelled`, or `unknown`). Cancellation closes the question before operation finish.

`preview_request` and `preview_result` are legacy protocol frames. Axon no longer offers the tool that emitted these requests.

### Ask a side question

`aside` takes up to 1 MiB of text and uses a snapshot of the conversation and current model. It neither queues nor blocks root work, executes no tools, and saves only usage. The reply returns `aside_id` immediately. One `aside_finished` follows with its own usage, and either an answer or an empty answer and an error. At shutdown it precedes the `shutdown` reply. A second pending aside is `busy`. `aside_cancel` frees its slot immediately; the cancelled aside still emits its finish. Any other aside ID is a no-op success.

### Retry and recover submissions

- `prompt`, `steer`, `follow_up`, and `append_entry` share one session-scoped `key` namespace. A key is optional and 1 to 256 bytes. Without a key, retries are not deduplicated.
- A prompt or queue reply means accepted, not saved. `committed` confirms an initial prompt; `delivered` confirms a queued input. Both come after sync and carry `entry_id`. For a promoted input, `delivered` follows its save, not its removal from the queue. An idle append replies with `entry_id` after sync.
- The durability barrier syncs the log, referenced images, and directories through the storage root (`storage_dir` or Axon home). The root's own directory entry must already be durable. When Axon creates a missing home for a new session, it also syncs up to the nearest preexisting directory. Logs resumed outside the sessions layout sync only their own directory. Publishing a new log requires hard links or a no-replace rename. Durability requires storage that honors sync.
- Without confirmation, durability is unknown even on a write failure. Resubmit with the original key and a new request ID. A saved key returns `{"duplicate":true,"entry_id":"ENTRY_ID"}` before busy, operation, or queue checks. `submission_pending` means the key is reserved by a pending input. Wait for delivery or finish. A rejected, removed, or undelivered input releases its reservation. An initial prompt never appears in `undelivered_request_ids`.
- A failed write or sync can cause later submissions to return `operation_failed`. Restart with `--resume` and retry using the same keys.
- `interrupted` describes an unfinished reply detected at startup: the log ends with user input, a tool result, or tool calls, and the run was not aborted. An explicit abort or a new assistant reply clears it. `abort` saves the stop as an abort; shutdown, EOF, and signals save it as an interruption; a crash saves nothing. `aborted:true` (omitted when false) means the last run was aborted with an unfinished reply and no message followed. It survives resume and leaves `interrupted` false.
- `continue` requires `interrupted:true` and idle root work. It starts a `continuation` with no new user input. Each top-level call saves a synced intent before it runs. A call without a saved result runs again only when the tool was replay-safe when it started and still is (`read`, `grep`, `find`), passing hooks and read-only mode again, at most three runs per call across restarts. Every other such call, including calls with no intent, gets an error in model context stating that the outcome is unknown and must be inspected before a retry. Recovery never replays a Codemode script. Message durability does not guarantee exactly-once side effects.

### Append entries and client metadata

`append_entry` saves a client record without starting a run. `kind` is 1 to 256 bytes. `text` and `images` make a user message for future model requests. Without them the record is history only; blank text counts as omitted. While a `prompt` or `continuation` runs, the entry queues at steering priority and receives `delivered` on save, including if committed during settlement. During `compact`, `check`, or cancellation, it returns `busy`. Appended entries do not determine `interrupted` on resume.

`append_entry` accepts opaque `data`; `prompt`, `steer`, and `follow_up` accept opaque `metadata`. Both are optional JSON values up to 1 MiB of encoded input. They survive resume and return in history and applicable durability events as equivalent JSON.

### Recover a submission after reconnecting

Query `state` on the same live worker. `pending_questions` is an array of complete `question` notifications in creation order; match notifications and snapshot entries by `question_id`.

`settled` is null until the latest accepted prompt clears the scheduler's completion barrier, which can include continuations, checks, and outstanding subagents. A detached shell job does not itself block settlement. Example:

```json
{"operation_id":"op1","key":"job","final_operation_id":"op3","outcome":"completed","assistant_offset":4021}
```

`operation_id` identifies the initiating prompt; `key` is present if submitted. `final_operation_id` is the last root operation in the tracked work. The first failure or cancellation sets `outcome` to `failed` or `aborted` and includes `error`; otherwise it is `completed`. A nonzero `assistant_offset` matches the latest tracked root assistant entry's `off`. An `operation_finished` that clears the barrier includes this object as `settled`; the barrier can also clear on a later scheduler wake. `state.settled` remains available until the next accepted prompt. Settlement and question receipts do not survive restart.

### Page history and follow a live reply

- `history_page` returns oldest first within the page. No cursor selects the newest page; `before_id` pages backward, `after_id` forward, excluding the named entry. Use the first or last returned `id`, respectively. IDs are stable across resume, including derived IDs for older entries. An unknown ID returns `not_found`.
- `before` is a nonnegative byte offset, clamped to log end. Pass the previous page's `start` to page backward by offset. `after` is a nonnegative byte offset that pages forward from the entry starting there; pass the previous page's `end`, which is where the read stopped even when the page shows no entry. `start` is the page's starting offset; `has_more` indicates more records in the chosen direction. `max_bytes` is positive, defaults to 65536, and is clamped at 262144. This is a log-byte target, not a wire-size cap. Records are not split, and linked tool calls and results can extend the page.
- Each entry has `id`, `kind`, `off`, `end`. A `message` entry has `message` and optional `metadata`; a `client` entry has `client_kind` and optional `data`, `message`, and `metadata`. A `check` may have `command`, `file`, `exit_code`, `passed`, `elapsed_ms`, and `open_steps`. A `compaction` marks summarization without hiding older entries. Other log record types are omitted.
- `tool_result` looks up the last saved tool result for `call_id` and its saved call if present. With no saved result it returns `not_found`. An in-progress result is not returned.
- `live` is null when idle. Otherwise it contains `text`, `thinking`, `streaming_calls` (tool names), `running_calls` (`tool_start` data in start order), and `truncated`. Apply subsequent root events for the operation: append deltas, add starts with a call, remove ends by call ID. On `assistant` or `retry`, clear text, thinking, streaming names, and truncation. On `run_start` or `run_end`, also clear running calls. On `operation_finished`, clear `live`.
- Text and thinking share 4 MiB. The first delta that would exceed it is skipped, sets `truncated:true`, and stops both strings growing until reset. `assistant.message` is authoritative, not the folded stream. Subagent events are not included in `live`.

### Lifecycle notifications

Notifications have `type` and do not echo the numeric request ID of a reply. Optional fields are marked in the table.

| `type` | Other fields |
|---|---|
| `operation_started` | `operation_id`, `kind` (`prompt`, `continuation`, `check`, `compact`), `request_id` (null for scheduler work) |
| `operation_finished` | `operation_id`, `outcome` (`completed`, `aborted`, `failed`), `error` (null on success), `undelivered_request_ids` (sorted array), optional `settled` |
| `question` | `operation_id`, `question_id`, `header`, `question`, `choices`, `multi`; optional `step`, `steps`, `back`, `previous` |
| `question_closed` | `operation_id`, `question_id`, `reason` (`answered`, `dismissed`, `back`, `cancelled`) |
| `preview_request` | `operation_id`, `request_id` (string), `action`, `port`, optional `local_port` |
| `aside_finished` | `aside_id`, `answer`, `usage`, `error` (null on success) |
| `client_tool_call` | `operation_id`, `id` (client call ID), `call_id` (tool event ID), `name`, `arguments` |
| `client_tool_cancelled` | `operation_id`, `id` (client call ID) |
| `mcp_unauthorized` | `server` |
| `event` | `source`, `operation_id`, `kind`, `data`, optional `subagent_id` |

A client-started operation's reply precedes `operation_started`, which precedes its root events. `operation_finished` follows root work and cleanup; one operation can contain multiple `run_start`/`run_end` pairs. Child events can arrive after finish.

```jsonl
{"type":"operation_started","operation_id":"op1","kind":"prompt","request_id":2}
{"type":"event","source":"root","operation_id":"op1","kind":"committed","data":{"request_id":2,"entry_id":"ENTRY_ID"}}
{"type":"operation_finished","operation_id":"op1","outcome":"completed","error":null,"undelivered_request_ids":[]}
```

### Core event notifications

`source` is `root` or `subagent`. Child events carry `subagent_id` and null `operation_id`; root events outside an operation also have null `operation_id`. Correlate tool IDs within each source. Durations are integer milliseconds. Provider and tool output that does not become an event is not streamed.

| `kind` | `data` fields |
|---|---|
| `run_start` | `{}` |
| `run_end` | `error` (null on success) |
| `delta` | `kind` (`text`, `thinking`, `tool_call`, `notice`), `text` (`tool_call` gives the name) |
| `assistant` | `message` |
| `tool_start` | `call` (tool-call block or null), `parent_call_id` (empty for top-level calls) |
| `tool_end` | Same as `tool_start`, plus `message` (nullable), `elapsed_ms`, `read` |
| `notice` | `text` |
| `retry` | `text`, `delay_ms` |
| `check_start` | `command`, `file` |
| `check_end` | `command`, `file`, `exit_code`, `passed`, `timed_out`, `cancelled`, `elapsed_ms`, `open_steps` |
| `run_record` | `record`: the run record, with fields as in `axon ask --json` |
| `committed` | `request_id`, `entry_id`, optional `metadata`, `offset` (the entry's byte offset in the log) |
| `delivered` | `request_id`, `entry_id` (both nullable), `text`, `display_text`, `images` (blocks), `display_images` (`name`, `mime`, `width`, `height`), `follow_up`, optional `metadata`, `client_kind`, `data`, `offset` |

`check_end` reports one attempt, not a gate verdict. Plan checks use an empty `command` and list unchecked steps in `open_steps`. `follow_up` records the submitted method even after promotion. Display images do not contain bytes.

A message has `role` (`user`, `assistant`, `tool`) and `blocks`. Optional fields: `call_id`, `tool_name`, `is_error` (always present for tool messages), `provider`, `api`, `model`, `thinking`, `usage`, and `stop_reason` (`stop`, `tool_calls`, `length`, `aborted`, or `error`). Block fields by `type`:

| `type` | Fields |
|---|---|
| `text`, `thinking` | `text` (possibly empty) |
| `tool_call` | `call_id`, `name`, `args` (JSON value or null) |
| `image` | `mime`, `blob` (session-local reference, not a URL) |

### Errors

Branch on `error.code`, not `message`. An error reply uses `id:null` when it cannot associate a valid new request ID with the error. Fatal errors terminate the connection, sending an error if output is usable.

| Code | Meaning |
|---|---|
| `invalid_frame` | Fatal framing or size violation |
| `handshake_required` | Fatal: the first request must be a valid `hello`; wait for its reply |
| `unsupported_version` | Fatal: reply includes `supported_versions:[1]` |
| `startup_failed` | Fatal: session configuration, open, or preparation failed |
| `invalid_request` | Invalid envelope or invalid or out-of-order ID after handshake |
| `unknown_method` | Method is not implemented |
| `invalid_params` | Invalid parameter shape or value, wrong mode, or repeated `hello` |
| `busy` | Existing work prevents acceptance, including input into a cancelling operation |
| `stale_operation` | The ID does not name the active operation |
| `wrong_operation` | The active operation cannot accept steering or follow-up |
| `queue_full` | Pending client input limit reached |
| `submission_pending` | Accepted input holds this key pending durability |
| `not_interrupted` | `continue` found no interrupted reply |
| `stale_question` | Question cannot be resolved; includes `reason` |
| `stale_preview` | Preview request is no longer open |
| `stale_tool_call` | No uncancelled outstanding client call with this ID and operation |
| `not_found` | No saved history cursor entry or tool result |
| `operation_failed` | Requested action failed, or work failed in a lifecycle notification |
| `cancelled` | Cancellation in `run_end`, `operation_finished`, or `aside_finished` |
| `settings_not_saved` | Thinking changed in memory, but saving its preference failed |

### Test a client with a scripted model

Supply `config.storage_dir`, an existing absolute directory, and `config.scripted_model`. Replace `STORAGE_DIR` with a temporary directory, and create `sample.txt` in the launch directory:

```jsonl
{"id":1,"method":"hello","params":{"version":1,"config":{"storage_dir":"STORAGE_DIR","scripted_model":{"replies":[{"blocks":[{"type":"thinking","text":"Inspect the sample."},{"type":"tool_call","call_id":"c1","name":"read","args":{"path":"sample.txt"}}],"usage":{"input":8,"output":2}},{"blocks":[{"type":"text","text":"Inspection complete."}]}]}}}}
```

After `hello`, send a prompt. Scripted requests consume replies in order and emit one delta per block. The agent runs the real `read` tool between replies; use `history_page` to see the saved result. The only model is `scripted/offline`; exhaustion fails the operation. Supply at least one reply and at least one block per reply. `text` and `thinking` take `type` and `text` only. `tool_call` takes a unique nonblank `call_id`, nonblank `name`, and an `args` object. Optional `usage` fields match `state.usage`, default to zero, and must be nonnegative and fit cumulatively. Resume starts a new script; use fresh call IDs. The provider needs no network or credentials, but developer tools and hooks are not sandboxed. Scripted sessions disable subagents.

### Start an isolated Soma session

Omit `config` for normal settings and provider discovery. For an isolated Soma session, replace `STORAGE_DIR` with an existing absolute directory and send credentials in `hello`:

```jsonl
{"id":1,"method":"hello","params":{"version":1,"config":{"storage_dir":"STORAGE_DIR","soma":{"endpoint":"https://soma.example","token":"TOKEN"},"models":["local/m"],"default_model":"local/m","default_thinking":"low"}}}
```

- `soma.endpoint` is an HTTP(S) URL with a host and without user information, query, or fragment. `soma.token` is a nonempty bearer token without ASCII spaces, tabs, or line breaks, and cannot start with `$`.
- With `soma`, supply `models`, `default_model`, and `default_thinking`, without `scripted_model`. Models must be distinct `provider/model` names from the endpoint's catalog. The default must be on that list and support the default thinking level. Invalid config shape fails the handshake; invalid configuration values fail startup.
- The session restricts model selection to the catalog snapshot. Logs, images, catalog data, and thinking preferences live under `storage_dir`. The token is not saved there. Use a separate root per credential set. Without `host`, developer workspace discovery still runs.
- With either explicit model mode, `--resume` must resolve inside `storage_dir`. Only the host may write there. This confinement catches misplaced paths and symlinks, not hostile local processes with write access.

### Host a conversation

Add `config.host` to either explicit model mode. `host.system` is required; `host.sections` is optional. For example, `{"system":"You are Ada.","sections":[{"name":"memory","text":"Ada met Sam."}]}`. The host prompt joins nonempty system and section texts with blank lines, in declared order. Each text is at most 1 MiB; section names are distinct and nonblank. Compaction uses Axon's summarization prompt.

Host mode skips developer instructions, skills, templates, hooks, checks, plans, scope fences, file search, configured MCP servers, and subagent definitions. Input text is not expanded. The server keeps the session and model credentials. Until `set_tools`, the model has only `context_recall`. Host mode offers no server workspace tools. Guest tools require [guest attachment](#guest-workspace).

| Method | Parameters and example | Result |
|---|---|---|
| `set_sections` | `sections` array of declared `name` and new `text`. `{"sections":[{"name":"memory","text":"Ada met Kim."}]}` | `{}` |
| `set_tools` | Required `builtins` and `tools` arrays. `{"builtins":["codemode"],"tools":[{"name":"memory_search","description":"Search memory.","parameters":{"type":"object"},"read_only":true}]}` | `{}` |
| `client_tool_result` | `operation_id`, `id`, `content`; optional `is_error`. `{"operation_id":"op1","id":"CALL_ID","content":[{"type":"text","text":"Found a note."}]}` | `{}` |
| `set_mcp_servers` | `servers` array. `{"servers":[{"name":"crm","url":"https://crm.example/mcp","token":"TOKEN"}]}` | `{}` |

- `set_sections` updates named texts only while no root operation runs. Names must be declared and unique in the update. Unnamed sections stay unchanged. `set_tools` replaces the set, including during a run. Each model request and its calls use the same snapshot. Declarations and section text are not persisted; supply them again on resume.
- `builtins` accepts unique names: `codemode`, `context_recall`, and with a guest, `read`, `write`, `edit`, `bash`. Empty arrays clear the respective sets. Codemode exposes selected tools as `tools.NAME(...)`.
- A client tool name matches `^[A-Za-z_][A-Za-z0-9_]{0,63}$`, is unique, does not start with `mcp__`, and does not shadow a registered built-in. `description` is at most 1 MiB. `parameters` must be an object JSON Schema. Axon checks `type`, `properties`, `required`, `enum`, and `items`, coercing loose argument types. Supported types are `object`, `array`, `string`, `number`, `integer`, and `boolean`; other schema keywords are passed to the model, not enforced. Read-only mode refuses tools declared with `read_only:false`.
- A client tool emits `client_tool_call` between ordinary tool events. Its `id` is a random 32-character hex string; `call_id` matches the model call ID or the nested script call ID (`PARENT.N`). Reply with `client_tool_result`: `content` holds text blocks (`type`, `text`) and image blocks (`type`, `name`, `data`). Text totals at most 1 MiB; images follow prompt rules. `is_error` defaults to false. The reply precedes `tool_end`. Cancellation emits `client_tool_cancelled`; results for cancelled or answered calls are stale.
- `set_mcp_servers` replaces the host's session Model Context Protocol (MCP) servers. Each needs a `name` and Streamable HTTP `url`; `token` is optional. Names must be distinct after escaping characters other than ASCII letters, digits, and `_`. URLs use HTTP or HTTPS with a host and no user information. Codemode exposes tools as `tools.mcp__SERVER__TOOL`; they are not offered directly. Tokens stay in memory and go only to their server as bearer credentials, with no redirects.
- An unchanged `name`, `url`, and `token` preserves the connection and tool list. A changed or removed server closes; old in-flight calls fail and cannot use new credentials. New connections discover tools on first use. HTTP `401` emits `mcp_unauthorized`; replace the token via `set_mcp_servers`. No configuration, tokens, or tool cache are saved. Shutdown closes the servers.

#### Guest workspace

Add `"guest":{"command":["BRIDGE","ARG"]}` to `hello.params.config`. This requires `host` and a nonempty argv with a nonblank executable name. Include the guest tools you need in `set_tools.params.builtins`. The trusted bridge runs on the server in its own process group, with inherited environment and no shell. Axon starts it on the first guest call, then exchanges only guest protocol frames on its stdio. The bridge carries the frames to `axon guest` in the workspace.

`axon guest` takes no arguments and loads no configuration, credentials, or session. It runs `read`, `write`, `edit`, and `bash` in its working directory. Paths can reach anything the guest user can access; neither the protocol nor the host establishes file or per-conversation isolation. Read-only mode on the host refuses `write`, `edit`, and `bash` before forwarding. The host orders writes by cleaned path, not by file identity. The guest has no image blob store: `read` sends a PNG, JPEG, GIF, or WebP inline, and the host stores it in the session's blobs as an image block, like a local `read`. The host checks neither the model's image input nor any host path. Command output arrives in the final tool result, with normal tool truncation. Command timeout and cancellation run in the guest; `bash` cancellation signals the command process group.

##### Guest protocol

This is a separate JSONL protocol. Request lines allow 64 MiB including LF; the bridge reader allows response lines of 10 MiB + 64 KiB including LF. Tool results contain text blocks (`type`, `text`) and, after an image handshake, image blocks (`type`, `mime`, `data` in standard padded base64). The guest keeps up to 1 MiB of text and appends a truncation notice when it cuts text. It refuses a `read` whose image exceeds 3 MiB with an error result.

The image handshake is optional. `hello` with `"images":true` asks for image blocks, and a guest that sends them answers `"images":true`. Without that flag on both sides, the guest sends text only, and its `read` of an image fails with a tool error. Older guests ignore the flag, and older hosts never send it.

| Method | Parameters | Result |
|---|---|---|
| `hello` | `{"version":1}` (first request); optional `"images":true` | `{"version":1,"tools":["bash","edit","read","write"]}`; `"images":true` when requested |
| `call` | `{"tool":"read","arguments":{"path":"sample.txt"}}` | `{"content":[{"type":"text","text":"Sample"}]}`; `is_error:true` for tool failure |
| `cancel` | `{"id":2}` (call ID) | No response; the call itself still answers |

```jsonl
{"id":1,"method":"hello","params":{"version":1}}
{"id":1,"result":{"version":1,"tools":["bash","edit","read","write"]}}
{"id":2,"method":"call","params":{"tool":"read","arguments":{"path":"sample.txt"}}}
{"id":2,"result":{"content":[{"type":"text","text":"Sample"}]}}
```

`hello` and `call` take positive integer `id` values. Calls can run concurrently and replies can arrive out of order. Avoid reusing IDs while calls are outstanding. `cancel` has no envelope `id`; unknown IDs are ignored. A tool panic within the call returns an error result, not a protocol error. Guest protocol error replies have `error.code` and `error.message`:

| Code | Meaning |
|---|---|
| `invalid_frame` | JSON decode failed or a request lacked a positive ID; reply omits `id` |
| `handshake_required` | Expected `hello` with version parameters |
| `unsupported_version` | Version is not 1 |
| `invalid_request` | After handshake, expected `call` with decodable parameters |
| `unsupported_tool` | Tool is not in the guest set |
| `duplicate_id` | A call with this ID is still running |

Guest protocol errors do not themselves end the stream. Oversized or unterminated lines stop the guest without a protocol error reply. EOF cancels calls and attempts to drain their answers. A termination signal cancels and waits for calls but need not drain output. A write failure or outbox overflow cancels the guest; each side caps waiting output at 64 MiB, aside from the batch in flight. Killing the guest itself without cleanup can leave its commands running.

##### Bridge failure

| Condition | Tool result at the host |
|---|---|
| Bridge cannot start or finish handshake | Workspace unavailable; nothing ran |
| Guest sends a protocol error for a call | Workspace refused the call |
| Bridge disconnects during a call, or frame cannot be read or written | Outcome unknown; no retry |
| Result body is invalid, exceeds the text limit plus truncation notice, or contains content other than text and handshake images | Outcome unknown |
| Image is not valid base64, is not the PNG, JPEG, GIF, or WebP its `mime` names, or the result's images exceed 3 MiB | Outcome unknown; nothing stored |
| Call cancelled | Aborted; host queues `cancel` for a sent call without waiting for a reply |

An unavailable guest never falls back to local execution. A stalled bridge does not block abort or shutdown. On disconnect or host shutdown, Axon closes both pipes, kills the bridge process group, and reaps it. A later call can connect again without rerunning the lost call. Processes outside the bridge's group remain the bridge's responsibility.

### Session host notifications

A client that identifies itself as `tui` in the host handshake can receive these additional notifications. They don't apply to `axon rpc` over standard streams.

- When `hello.state.runtime_updates` is true, use the initial `agents`, `running_jobs`, `mcp_enabled`, and `mcp_connected` values and apply `runtime_changed` snapshots. Replace the usage, context, working directory, check status, jobs, MCP counts, and agent list together. A missing optional count means zero. `age_ms` is the elapsed time at the snapshot. The host doesn't send updates just because time passes.
- `provider_wait` identifies an `operation_id` and a boolean `waiting`. It indicates that a model connection is waiting for a provider restart. Clear the indicator when the operation finishes.

A client can use the optional `offset` on `committed` and `delivered` events to anchor transcript rows in the log. The `mcp` method also accepts the `login` action when the server offers it. Login runs on the host. A failed login returns `mcp_login_failed` without exposing credentials.

## Decisions

- 2026-11-18: Use versioned stdio JSONL with one root per process so clients can manage the session as a child process.
- 2026-11-18: Separate acceptance, durability, and finish so clients can correlate work without blocking on the model.
- 2026-11-18: Abort on disconnect and bound output so stalled readers do not leave unbounded work or buffered events.
- 2026-11-18: Keep `steer` and `follow_up` text-only in version 1; `prompt` carries image input without adding image handling to those queues.
- 2026-12-16: Accept `images` on `steer` and `follow_up` with prompt's validation and storage, so clients can queue live image input. Version 1 servers before this change reject the field with `invalid_params`.
- 2026-12-07: Host mode requires explicit configuration so it does not inherit developer discovery.
- 2026-12-07: Run guest tools at the tool level, not the file level, to keep native tool semantics without a remote file-system abstraction.
- 2026-12-10: Recover questions and settlement from live state so reconnecting clients do not need event replay.
- 2026-12-10: Keep the guest workspace and RPC in one contract so host attachment and workspace behavior change together.
