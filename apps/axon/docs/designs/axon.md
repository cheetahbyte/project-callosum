# Axon

Describes Axon as built. Change it in the same commit as the behavior.

## Overview and goals

Axon is a terminal coding agent in Go for a developer working in a repository.
A long-lived terminal pane can remain open without polling or keeping the full
presentation of its conversation in memory. Commands, hooks, and tools run with
the user's permissions. Axon is not a workspace sandbox.

This spec covers the developer session and its interfaces. See the [RPC spec](rpc.md)
for wire behavior, including isolated and host modes.

## Interface and transcript

### Startup and shutdown

- `axon` opens the alternate screen on a terminal. The start screen has an
  optional logo and build label, a centered input box, startup notices, and a
  status line. The welcome signal is static. With the header enabled,
  clean, timestamped commit builds check `go list -m -json` for a newer
  `@latest` once in the background. Show `axon update` beside the build
  label only for a newer revision. Ignore errors and time out after eight
  seconds. The first message switches to the session layout. Nonterminal
  interactive output produces an error directing the user to `axon ask`.
- If a usable model cannot be set up, report the error and exit. On ordinary
  startup or resume, paint before preparing tools and restoring model state.
  During open, accept draft edits and defer actions that need the session.
- Two Ctrl+C presses on an empty idle prompt, Ctrl+D on an empty prompt, or
  `/quit` exits. While a run is active, Ctrl+C interrupts it instead. Shutdown
  runs the session cleanup described under Architecture and restores the terminal,
  including bracketed paste and mouse modes. A session with saved messages prints
  its resume command on the normal screen.

### Live output

- Pin the input box, hints, and status line. The transcript follows output only
  while at the bottom. Submitting a prompt also moves the view to the bottom.
- Show a user message as a shaded block with a dim `>`. Render model Markdown
  by block. Hold up to eight completed rows beside the unfinished block, until
  the reply can be classified. If it ends in tool calls, show dim narration
  marked `·`, with a two-column continuation indent. Otherwise commit an answer
  unmarked at column 0. If the hold overflows, commit as an answer and stream
  the rest directly instead of reclassifying committed rows.
- The transcript has two views. The quiet view is the default; Ctrl+O switches
  to the detailed view and back for the rest of the session. Both views'
  rows are rendered once and stored in the same ring, each line marked as
  quiet-only, detail-only, or shown in both. Switching changes which lines
  are drawn, scrolled over, searched, and selected; it renders nothing again.
- Tool rows use a `▸` marker: dim while running, green for success, red for
  failure. Dim the name and summary, not the argument. While a run works, show
  running calls in the live region and summarize finished calls in the quiet
  view. Hold finished calls
  as a group, at most 32, until other visible output, a check, an edit, or
  run end. Consecutive tool-only assistant turns share a group. Thinking is
  shown in sequence only in the detailed view and normally does not split a
  group; flush after 128 buffered thinking rows to bound the pending output.
  Then commit each call's rows to the detailed view and one dim activity row
  to the quiet view, such as `▸ 4 reads · 2 searches · 3.1s`. The time spans
  the group's calls and is omitted when unknown, as in history. Indent nested
  calls under their parent. Show at most five error rows for a failed call,
  with an omitted-line count. Show elapsed time for a call taking at least
  two seconds and for every script.
- A failed call is hidden from the quiet view only when a later call of the
  same group resolves it: the same tool with identical arguments, or an edit
  or write of the same file, succeeds. Any other failure stays in both views.
- A successful `edit` or `write` flushes the group and stays in both views
  where it happened, with its diff.
- Show a passed check only in the detailed view, as one row such as
  `▸ Check(./scripts/check.sh) · passed (1.3s)`. A failed check stays in both.
- Clicking a tool row opens the recorded result; a group opens its first
  result. Store the target on the row, not in terminal escapes. Load the result
  from the session file off the interface loop; release it when the panel closes.
  History groups calls across assistant messages the same way, without
  times or nested presentation.
- The working indicator shows the current operation, elapsed time, output
  tokens, and the interrupt key. Its 120 ms ticker runs during work, including
  while subagents are still active after the main run. When there is no work,
  stop it. A tick updates the indicator and affected footer, not all history.
- The run summary is one dim row in the detailed view. Show outcome, wall
  time, tool and subagent
  calls, reads and scripts, edits, input and cache share, output and reasoning
  share, known cost, and request count when greater than one. Omit parts to fit
  rather than wrapping. Count distinct files changed by the main agent’s `edit`
  and `write` calls, including calls in scripts. Count lines in those
  replacements and new files, not a net working-tree diff. Omit line totals
  if a `write` overwrites existing content. Do not count unreported changes
  from shell commands, hooks, or subagents. The usage delta includes subagents
  and compaction requests.
  Queued messages delivered during the run share its summary. A notification
  that starts work after idle starts a new run. `runSummary: false` hides the
  summary rows of both views.
- The quiet view ends a run with one dim outcome row of the parts that are
  known: interrupted or failed, the last check (`Check passed` or
  `Check failed`), the edited line totals or file count, and the wall time,
  such as `✓ Check passed · +1 −1 · 8.4s`. A run that ended normally without a
  check or an edit gets no row, so time never stands alone.

### Rendering and navigation

- Make model control characters visible. Render Markdown by block rather than
  parsing the whole reply on each frame. `highlight` controls a built-in
  line-oriented lexer for fenced code. Unknown languages render plain.
- When `mermaid` is enabled, show pending source until the fence closes. The
  bounded `internal/mermaid` adapter invokes `mermaid-ascii` in a disposable
  Axon subprocess with a one-second deadline. If the result is unsupported, fails,
  or exceeds limits including terminal width, show the source. Commit a
  successful drawing as ordinary transcript rows.
- When `images` is enabled and the terminal speaks the kitty graphics
  protocol with Unicode placeholders (kitty, Ghostty, WezTerm, Rex), a
  paragraph that is only a Markdown image of a local PNG, JPEG, or GIF renders
  as the picture. Axon sends the image once, quiet, as a virtual placement,
  and commits placeholder rows: text cells whose foreground color names the
  image, so the rows scroll, wrap, and cap like any other line, and the
  terminal keeps the pixels. The picture is fitted to the transcript width and
  at most 20 rows. Any other image, terminal, or failure keeps the
  `[image: alt]` text.
- `links` controls OSC 8 hyperlinks in rendered Markdown. Permit `http`,
  `https`, `mailto`, and `file` in rendering, but only the first three in the
  click opener. Pass only renderer-authored OSC 8 sequences through the scanner;
  user and tool output are not linkified. Match press and release on a cell
  before opening its link. `mouse: false` leaves the mouse to the terminal.
- Page Up and Page Down scroll one page less a line. Shift or Ctrl with Up or
  Down scrolls one line; the mouse wheel scrolls three lines per notch. Home
  and End jump when the prompt is empty; Ctrl+Home and Ctrl+End always jump.
  While scrolled back, show how many rows remain below the viewport.
- Drag to select text, double-click for a word, or triple-click for a line.
  Releasing a selection copies it to the clipboard. Esc clears the selection.
- Ctrl+F searches rendered lines currently available, including loaded history
  but not the unread session file. Match a literal substring within one line,
  with case sensitivity only when the query contains uppercase. Highlight
  visible matches without changing stored rows. Start at the nearest match at
  or before the view anchor, wrapping to the newest if needed. Enter, Down, or
  Ctrl+N advances; Shift+Enter, Up, or Ctrl+P goes back. Esc or Ctrl+C closes
  search without sending the draft or interrupting the run. Scrolling still works.
- Resize redraws the frame, not the source of finished output. Cut visible
  lines to the new width; widening does not reflow them. Preserve the viewport
  anchor or bottom-follow state. Discard history pages rendered at the old width.

### Status line and terminal status

- Default status segments are `cwd`, `git`, `context`, `background`, `subagents`,
  `cost`, and `elapsed`. The model and thinking level are shown by the input.
  Available segments also include model, thinking, cache use, and MCP connection
  counts. `git` follows the working directory and can show branch, changes, and
  pull request information. Refresh it on events, not by polling.
- If switched to another directory, prefix `cwd` with the session directory's
  name. At narrow widths drop right-hand segments first, then the prefix, then
  git, then shorten the working directory. Read-only and failed checks have
  their own indicators.
- `theme: auto` queries the terminal for background color without waiting for
  it; `light` and `dark` select shading explicitly. `icons: nerd` selects Nerd
  Font icons. `accent` controls the accent color.
- Report `idle`, `working`, `blocked`, `done`, and `error` via the Program
  Status Protocol (OSC 7501). The message can be the prompt, a question, a
  short answer preview, or an error. Done and error persist until the next key.

## Input, commands, and keys

### Command dispatch and completion

A recognized built-in in the first word dispatches as a command. A named
prompt template expands with its arguments and submits; unrecognized text is
passed to the model. The same built-in registry drives the slash menu. While
editing its first word, prefix matches precede substring matches, ignoring
case. The menu shows commands, templates, and skills. Its active row uses the
accent color and `❯`; it shows at most ten entries at once.

- Up, Down, Ctrl+P, and Ctrl+N select. Tab completes without running and leaves
  room for arguments where applicable. Enter runs a selected built-in with no
  arguments or optional arguments, including `/tasks` and `/compact`. Enter on
  `/cd` or `/btw` instead completes the command so an argument can follow.
  Esc dismisses the menu without changing the draft; the next Enter uses
  normal dispatch.
- The inline `/skill:` menu completes only its token. `/skill:NAME` expands
  outside inline or fenced code in the model's copy of the message. An unknown
  skill is left unchanged and produces a warning.
- Pickers use the prompt panel, preserve the draft, and show a temporary filter
  in the input. Use arrows or page keys to move, Enter to confirm, and Esc to
  close. `?` at an empty prompt shows shortcut help.

| Command | Behavior |
|---|---|
| `/model`, `/model refresh` | Choose a model or rediscover the local Soma model catalog. |
| `/effort`, `/scoped` | Choose thinking level or edit the enabled model list. |
| `/new`, `/resume` | Start a new session or select a saved session. |
| `/cd` | Change working directory or return to the session directory. Requires `changeDirectory`. |
| `/compact`, `/context` | Compact now, optionally with instructions, or inspect context use. |
| `/btw` | Ask a one-shot side question. |
| `/handoff` | Write a handoff and continue from it in a new session. |
| `/ro` | Toggle read-only mode. |
| `/mcp`, `/tasks`, `/agents` | Open the corresponding panels; `/tasks stop ID` stops a local background job. |
| `/restart`, `/quit` | Restart the client on the session or quit. Restart requires an idle prompt. |

### Drafts, paths, and images

- Shift+Enter or Ctrl+J adds a newline. Up and Down move through multiline
  input, then through prompt history. Ctrl+C clears the draft when idle.
  The prompt hint row shows a dim **Run on: Local** label when there is room.
- Ctrl+E at an empty idle prompt opens **Run on** in the shared picker. Only
  then look for Glia and list active tasks with `glia list --json`. Without
  Glia, offer only Local. Confirm before `glia start --no-attach --json`.
  Dismissing progress prevents automatic attachment, not provisioning.
  Suspend the local terminal and run `axon attach --label ID -- glia rpc
  --broker ID`. Detaching returns to the local session without moving history.
- An `@` at the start of input or after whitespace offers files relative to the
  working directory. Quote the token to include spaces. Tab or Enter inserts
  the selected path without submitting. Completing or sending it does not
  inline the file; the model reads the path itself. The editor highlights
  references to existing paths in submitted text. `@agent-NAME` instead
  offers enabled agents and asks the model to delegate to the named agent.
- File completion uses fsearch when configured and available. Otherwise it
  uses a bounded `fd` listing for the open menu; if neither is available,
  show an explanation. Fetch results off the UI loop and discard stale ones.
- Ctrl+G opens the draft in `VISUAL` or `EDITOR`, via `/bin/sh`, in the working
  directory, using a temporary Markdown file. Leave the alternate screen and
  suspend the key reader while the editor owns the terminal. Work may continue
  without painting. On success take the saved text without trailing newlines;
  on failure retain the draft. Keep attachments and do not submit.
- Ctrl+V attaches a clipboard image. A bracketed paste of only existing image
  paths attaches those files instead of inserting the text. Accept PNG, JPEG,
  GIF, and WebP by signature, up to eight images, with no Axon file-size limit or
  resize step. Normal paste inserts text. Providers can impose their own limits.
- An inline `[Image #1]` marker is one editable unit; deleting it removes the
  attachment. An image-only message is valid. Submission shows markers but no
  preview. Prompt history recalls text without attachments. The model gets text
  followed by image blocks, and hooks get the text only. Repeat `--image PATH`
  with `axon ask` to attach files.

### Runs, queues, and interrupts

- Enter while busy queues steering after the current reply's calls finish and
  before the next request. If the reply was final, steering starts the next
  request of the same run. Alt+Enter queues a follow-up when busy and submits
  normally when idle. Drain steering first as a batch; take follow-ups in order,
  one when the run would otherwise end. Only a delivered message joins the
  conversation, and delivery does not run `UserPromptSubmit` again.
- Queue rows identify steering as `steer` and follow-ups as `next`. Alt+Up
  recalls queued messages. Interrupt restores undelivered inputs, separated by
  blank lines, ahead of the current draft and preserves their images.
- Esc or Ctrl+C cancels work, including active model requests and foreground
  command process groups. Keep partial assistant text marked as aborted, keep
  completed tool results, and record `Operation aborted` for unfinished calls.
- Retry transient provider failures up to three times with backoff, allowing a
  provider delay up to 60 seconds. Exhausted quota is not a transient failure.
  Surface retries while waiting and return to the prompt after the last failure.
- `/btw QUESTION` takes a snapshot of the next model request, omits unmatched
  trailing calls, and uses the selected model, thinking level, system prompt,
  and tool specs. It makes one request with no tool execution, records usage
  only, and changes neither the conversation nor the queues. Run one side
  question at a time. Show the question, waiting state, and Markdown answer
  in the scrollable **Aside** panel above the input, without writing to the
  transcript. Esc closes the panel and cancels a pending question before it
  cancels the main run. Changing sessions or opening Agents or Tasks closes
  the aside and cancels it if pending.

## Sessions and context

### Logs and resume

- Persist complete entries to an append-only JSONL session. The header includes
  format version, ID, creation time, session directory, and optional parent.
  Refer to images and full tool outputs in the session's blobs directory.
  An unused session can remain without a log file. Ignore a torn final entry
  on open. For unmatched tool calls, supply an in-memory error that warns
  the model to verify the unknown outcome before retrying. Keep recorded
  cancellations distinct from missing results. Save each top-level tool
  result as its call ends, even while an earlier sibling still runs. Live
  and on replay, model context holds a reply's results in call order: a
  result saved early waits in memory for the earlier calls of its reply.
- Before a top-level tool call runs, after its PreToolUse hooks and its turn
  in the batch, sync a `tool_intent` entry with the call ID and whether the
  tool was replay-safe. Sync its result when the call ends. A call whose
  intent cannot be saved does not run, and the run fails with the write
  error. A tool is replay-safe only when it opts in (`core.Replayable`);
  `read`, `grep`, and `find` do, and `bash`, `edit`, codemode, and every
  other tool do not.
- Before a nested call runs a tool that is not replay-safe, sync a
  `tool_nested` intent. Sync its outcome when the tool returns.
  A nested call whose intent cannot be saved does not run and returns an
  error to its parent. Outcomes of replay-safe nested calls are written
  unsynced. The unknown outcome of a top-level call lists its nested calls
  from the last reply as ok, error, or outcome unknown, at most 50 ended ones
  by name plus a count, and tells the model not to rerun the whole call,
  since errors and unknown outcomes may have taken effect in part.
- An explicit continue of an interrupted reply runs a call again only when
  its last intent was replay-safe, its current tool is still replay-safe,
  and it has used fewer than three attempts, counted by saved intents across
  restarts. The rerun passes through validation, read-only mode, and hooks
  like any call. Every other call without a result, including calls from logs
  without intents, gets an unknown outcome in model context. Recovery
  does not rerun it. No daemon or startup path continues by itself.
- A run cancelled with an unfinished reply saves a `stop` entry: `aborted`
  when the user stopped it (Esc or Ctrl+C in the terminal, Ctrl+C in `axon
  ask`, RPC `abort`), else `interrupted` (shutdown, signals, client loss). A
  crash saves none. A reopened log with an abort is not interrupted, so
  continue does not apply; the next message clears the abort.
- `axon -c` continues the latest session for the launch directory. `axon
  --resume ID` opens a specific session and keeps its recorded session directory.
  `axon ask` sessions are eligible for ordinary resume; subagent logs are not
  listed in the ordinary resume picker. `/new` starts anew in the launch
  directory, retaining model and effort. The log is linear.
- Resume paints recent entries and the prompt before full restoration, then
  accepts deferred input when the session is ready. Load older transcript pages
  by file offset off the UI loop. Reject pages from a replaced session or old
  layout. Page boundaries respect call/result groupings; a large entry can span
  pages. Compaction and collapse affect the model's view, not persisted history.
  Live notices and grouping are not replayed. Trace bookkeeping does not become
  transcript content.

| Log entries | Purpose |
|---|---|
| `message`, `injected` | User, assistant, tool, or injected context; retain usage and provider data needed to replay. |
| `model_change`, `mode`, `cwd` | Model and effort, read-only state, and last saved working directory. |
| `collapse`, `compaction` | Recall handles, summary, keep boundary, and carried hook and directory context. |
| `check`, `subagent`, `usage`, `codemode_store` | Check report, child metadata, separately recorded usage, and stored script values. |
| `compress`, `tool_nested`, `retry`, `client` | Compression, nested call and retry telemetry, and RPC client bookkeeping. |

### System prompt and context limits

- Assemble base and tool guidance, `APPEND_SYSTEM.md`, instruction files, a
  skills index, and the environment. Read `~/.agents/AGENTS.md` and the config
  root's `AGENTS.md`, then from the filesystem root down to the session
  directory choose the first of `AGENTS.override.md`, `AGENTS.md`, and
  `CLAUDE.md` in each directory. Ignore missing files and deduplicate resolved
  paths. The index uses a nonblank `prompt-description` in place of `description`
  without changing the command menu. A skill with `disable-model-invocation` is omitted from the model's
  index but remains available through `/skill:`.
- Collapse tool results older than the last eight turns and larger than 2 KiB
  when context crosses 75% of the window by default. Replace them in model
  context with handles; `context_recall` retrieves the original result. Collapse
  in batches. A turn is one model reply plus its tool results.
- Compact before exceeding the window minus a 16,384-token reserve. Summarize
  older context, including files read or modified, and retain around 20,000
  recent tokens by default. Keep calls with their results. Retry a provider's
  context-window error once after compaction. Run PreCompact hooks before it
  and carry fresh SessionStart context into the compacted view.
- `/context` reports estimated usage by category, standing prompt cost by
  source, tool spec cost by tool, and the provider's last cached and uncached
  input counts. Rebuild model context on replay from the compaction boundary
  with applicable collapses; never read history pages from this context.

### Working directory

The session directory owns the log, resume listing, system prompt, skills, and
stdio MCP server directory. The working directory controls tools and status.

- `changeDirectory` is off by default. When on, the main agent can call
  `change_directory` with `path`. `/cd PATH` makes the same switch; `/cd` alone
  returns to the session directory. Resolve relative paths against the working
  directory and expand `~`. Enter the exact existing directory, not its repo
  root. Invalid destinations leave the session unchanged.
- Capture the directory once per reply for every call, including hooks,
  nested calls, and any jobs or subagents it starts. A change applies to the
  next reply, not to other calls in the same batch. Existing children and jobs
  keep their directory. Subagents and codemode scripts cannot call
  `change_directory`.
- Inject a directory note and newly applicable instructions when moving. Keep
  the system prompt and skill set fixed. Do not reinject instruction files
  already in the system prompt or live context. Compaction carries the current
  directory note and instructions not otherwise retained, but does not carry
  instructions solely because a directory was visited earlier.
- Save a changed `cwd` before a model request, not one entry per intermediate
  switch. Resume uses the last saved directory when enabled. When a saved or
  active directory goes missing, fall back to the session directory and notify
  the user. Refresh working-directory-dependent UI after a switch.
- For tool hooks the working directory comes from the call. For other hooks it
  is the directory when the event fires. `CLAUDE_PROJECT_DIR` stays the session
  directory. A subagent appending the parent prompt can receive its own
  applicable directory instructions that the system prompt lacks.

### Directory completion

- For enabled `/cd`, a nonempty argument on a single line, with the cursor at
  its end, can request fsearch directory matches. A single-component fragment
  searches under `cdSearchRoot` (the whole index if empty). An explicit parent
  path instead scopes to that parent, resolved against the working directory
  if relative. Use only the final component for fuzzy ranking.
- `.`, `..`, `~`, a trailing slash, or whitespace in the final component
  leaves completion closed. A simple fragment can find a name with spaces.
  Do not parse shell quotes or escapes. Keep at most 50 candidates; only show
  existing in-scope directories, in ranking order, without duplicates.
- Tab or Enter accepts a full absolute path, without quoting, and keeps the
  menu closed until the draft or cursor changes. A second Enter runs `/cd`.
  Esc dismisses completion and leaves manual dispatch available. If fsearch
  is unavailable or fails, show an explanation rather than traversing disk.
- Keep one search in flight and only the latest waiting query. Match a result
  to the session, directory, argument, and cursor before displaying it. Cancel
  when the completion context disappears; closing the client is terminal.

## Tools

### Execution and file tools

- Execute independent calls from one reply concurrently; return results in
  call order. Read-only and error-streak reminders count calls in the order
  they end. Calls that ask the user run in isolation from other tools. If a
  reply reaches its output limit, do not run its partial calls: report that
  the reply was truncated. Tool calls use no permission prompts. Hooks and
  read-only mode can refuse a call; project checks have a separate approval.
- Use one call pipeline for top-level tools and codemode children. Run each
  PreToolUse hook for its call; there is no barrier requiring all hooks to
  finish before any tool starts. Within a batch, preserve same-file write
  order after hook rewrites. A cancelled queued writer must not release its
  successor ahead of an active predecessor. Forward file changes from results
  to scope checks and usage tracking, rather than inferring them from names.

| Tool | Interface and limits |
|---|---|
| `read` | `path`, optional 1-based `offset` and `limit`. Text is bounded to 2,000 lines or 50 KB with a continuation footer. Supported images return image blocks. |
| `write` | `path` and `content`. Creates parent directories. |
| `edit` | `path` and `edits` of `oldText` and `newText`. Validate unique, nonoverlapping matches against the original before writing. If exact matching fails, allow the supported whitespace and Unicode normalization. |
| `ls` | Optional `path` and `limit`. Sorted entries with dotfiles and directory markers. |
| `grep` | When built in, use `rg` with a pattern, optional path, glob, match flags, context, and match limit. Bound output to 50 KB. |
| `find` | When built in, use `fd` with a pattern, optional path, and limit. Respect ignore files. |
| `ask_user_question` | Ask one to four questions in the prompt panel. Accept an option or typed answer and allow revisiting previous answers. Without an interactive user, return an error. |

When Bash is available, omit the direct `ls`, `web_search`, and `fetch_content`
schemas. Use shell `ls` and the web commands below. Set `AXON_BIN` in Bash
commands to the running executable so this works outside `PATH`. Keep the
native implementations available to codemode and to agents without Bash.
Leave client-defined host snapshots unchanged.

With `search: auto` or `fsearch`, try the installed `fsearch mcp` child during
session preparation. Expose `grep` and `find`. When the server provides
`multi_grep`, accept its literal `patterns` in `grep` instead of `query`.
Keep `multi_grep` for codemode and agents without `grep`. A failed handshake falls back to the built-in tools with a
warning. Scope relative paths to the call directory. Restart a dead child on a
lookup as needed without swapping the session's declared schemas. `search:
builtin` selects `rg` and `fd`; a missing executable produces an installation
hint. Axon validates tool arguments against their schemas with loose coercion.

### Bash and background jobs

- Run `bash -c` in the reply directory with inherited environment and configured
  variables. Apply the configured prefix unless the command already begins
  with it or a skip string. Default timeout is 120 seconds; zero disables it
  and the maximum is 600 seconds. A timeout kills the process group. Nonzero
  exit marks the result as an error and reports the code.
- Bound foreground output to its last 2,000 lines or 50 KB, saving full output
  to a file when truncated. The `trs` compression path can reduce what the
  model sees; log the compression outcome separately.
- Explicit `run_in_background` returns a `bg-N` ID without waiting for exit.
  A foreground command still active after `bash.backgroundAfter` (30 seconds
  by default) detaches with the same process, log file, and timeout. Set zero
  to disable auto-detach; `to_background_after` overrides it per call.
  The tool description asks the model to respect the configured delay unless
  asked to override it, start long interactive tests and builds in the
  background, and wait for the exit notice before reporting success.
- Detached jobs write to a file in session blobs. A job exit or timeout sends
  one notification with the log path and a tail; it can start a new local
  interactive turn. `task_stop` with `task_id` stops the job and its process
  group, suppressing the ordinary exit notice. Subagents and guest execution
  do not offer background jobs.
- `/tasks` always opens the local panel, including for an empty list. Show
  command, state, and ID. Enter opens a bounded output tail and names its log;
  Ctrl+X stops the selected running job. `/tasks stop ID` works directly.

### Web retrieval

See the [glossary](../../GLOSSARY.md) for direct and rendered fetch.
Expose `axon search` and `axon fetch` without loading a model or session.
Use the same retrieval logic and limits as the native tools:

- `fetch_content` takes `url` or `urls` (up to ten). Default to direct fetch.
  GitHub handling is available in this mode. Return readable Markdown and a
  continuation offset for long results.
- `render: true` sends every URL in the call to Cloudflare Kitesurf for one-shot
  rendered fetch. Require both `AXON_KITESURF_ACCOUNT_ID` and
  `AXON_KITESURF_API_TOKEN`. Credentials go only to the fixed provider endpoint.
  Accept HTTP(S) URLs, use a 30-second deadline, bound the response, and extract
  readable Markdown from returned HTML. Repeat `render: true` for continuation.
  Cache rendered results separately from direct fetches, keyed by account.
  Report a render failure without switching fetch modes.
- `web_search` uses DuckDuckGo and returns titles, URLs, and snippets for one
  or more queries without an API key.

## Codemode and MCP

### Script boundary

`codemode` takes `code` in Starlark. The native interpreter runs in-process,
with a fresh thread and globals for each invocation, and returns only explicit
script output. Set `codemode: true` to offer it regardless of configured
servers. If absent, offer it when an enabled MCP server can expose script tools.
`false` disables it; warn when that makes configured MCP tools unreachable.

- `tools.NAME({...})` invokes a permitted tool synchronously. Built-in script
  tools are `image`, `grep`, `find`, `multi_grep`, `bash`, `edit`,
  explicitly supplied legacy `read`, `write`, `ls`,
  `fetch_content`, and `web_search` when in the toolset. Visible MCP tools use
  `tools.mcp__SERVER__TOOL`. Script calls cannot recursively invoke codemode
  or call session controls. A failed call yields an error value with an `error`
  attribute; scripts can inspect it without stopping.
- `parallel` runs independent calls and returns results in submitted order,
  with at most 16 calls running at once. Same-file writes follow the tool
  pipeline's ordering rule. `ALL_TOOLS`, `search_tools`, `describe_tool`, and
  `describe_namespace` discover available tools and their schemas. MCP search
  can connect as needed; a direct call by name does not require prior search.
- `text`, `print`, and `image` emit output. JSON helpers are provided.
  `store` and `load_value` preserve bounded JSON values in the session log
  across invocations and resume. Values are limited to 256,000 characters
  each and 1,000,000 total. Interpreter access to files, network, clock, and
  modules is absent; access is through the offered tools.
- Execution is limited to 10,000,000 steps. The first line can specify
  `# @options:` followed by a JSON object with `max_output_tokens` (default
  10,000; range 100 to 100,000) and `timeout_ms` (optional, at least 100).
  On output truncation keep the start and end and save full text in a blob.
  A script error is a normal result beginning `Script failed`; caller
  cancellation returns `Operation aborted` as a tool error.
- Nested calls use ordinary hooks, with `parent_tool_use_id` identifying the
  script call. Their results and timings contribute to tool counts and trace
  bookkeeping. The parent's model receives the script's output and applicable
  reminders or injected hook context, not a series of nested tool messages.

### Model Context Protocol

- Merge `~/.agents/mcp.json` with the config root's `mcp.json` by server name;
  the root's entry replaces the shared entry. Missing files are harmless;
  report errors in one without discarding the other. Stdio starts in the
  session directory; HTTP uses the configured endpoint and authentication.
- Expose tools only through codemode. Default exposure is `codemode`;
  `hidden` excludes a server or tool. `toolExposure` sets per-tool exposure.
  Compatibility values `direct`, `deferred`, and `codemode-deferred` resolve
  to `codemode`. Keep the model-facing tool specs stable during the session.
- An interactive session connects enabled servers in the background after
  painting and preparing the prompt. Session replacement starts its own
  connections. A script needing a server early waits for that server alone.
  Headless `axon ask` connects on demand. Discovery caches a successful tool
  list for the session, including an empty one.
- `/mcp` shows a live panel of configured servers, connection or login state,
  and tool counts. Select a server to reconnect with `r`, log in with `l` when
  available, or toggle it for this session with `d`. With no servers, show a
  notice. `axon mcp list` reports configured servers without connecting.
- Use `axon mcp login SERVER` for HTTP OAuth. Axon keeps MCP credentials in an
  owner-readable store and refreshes tokens when needed. A configured header
  is distinct from OAuth; report when the server rejects it. Successful
  connection or discovery must clear the stale error attached to that state.

## Subagents

### Calls and permissions

- `Agent` selects a named definition (`subagent_type`) with `prompt` and
  `description`. Background is the default and returns an ID; foreground
  waits for the result. A child shares the process but has its own conversation
  and log recording its parent. Defaults come from the definition; calls may
  override `model`, `thinking`, and `max_turns`. Unset turn limit means no limit.
- `get_subagent_result` takes `agent_id` and returns final text or status at
  once. It never blocks: to wait, the parent ends its turn and the completion
  notification wakes it, or it runs the agent in the foreground.
  `steer_subagent` sends a `message` to a running agent. Resume a finished or
  paused agent with `Agent` and its `resume` ID; it keeps its conversation and
  directory and takes a fresh turn budget.
- A background child can call `ask_parent`. The manager delivers the question
  to the parent's conversation, and `answer_subagent_question` supplies the
  answer by ID. Foreground runs omit `ask_parent` because the parent waits
  for the child to finish. A resume uses the new run's mode. The manager
  can decline an unanswered question when the parent goes idle.

32. Subagent delegation is opt-in. Only a root `Agent` spawn with
    `can_delegate: true` grants its direct subagent one additional level of
    foreground-only workers. Workers cannot delegate. Resume preserves the
    original capability, ignores a new `can_delegate` argument, and defaults
    old logs without it to false. Leads and workers share eight running slots;
    further starts wait. Cancelling a lead cancels the subtree, including
    queued workers. The live Agents box nests workers under their lead.
- `/super TASK` expands a built-in coordination prompt unless a user template
  overrides it. On spawn, choose the call model, then the definition model,
  then `defaultLeadModel` or `defaultWorkerModel`, then the parent model.
  Skip unavailable definition and role defaults. Resume keeps the original model.

### Turn limit and presentation

- A turn-limited child finishes the last allowed reply and its tool results,
  then pauses. Its result includes the last text, edits and writes with line
  counts (including nested calls, excluding bash changes), dropped steering
  count when applicable, and a suggested `Agent` resume call. Unclaimed
  background results notify the parent; consuming one avoids a duplicate.
- Show the display-only **Agents** box near the prompt when agents are active.
  Show questions before working leads; finished rows can remain for the current
  turn. Nest workers with summaries when space is limited. Keep state counters
  and stats readable within terminal width and height budgets.
  Label agents with delegation permission **Lead** and all others **Worker**,
  regardless of depth. Connect nested workers to their lead with dim branch lines. Show the model in parentheses after the name, then the task, elapsed time, and tokens inline. Show questions and errors, but leave live tool calls to `/agents`.
  Use readable model labels in the UI without changing model references. Exclude worker usage from the lead's displayed tokens.
  The box takes no keyboard focus and yields to prompt panels.
- `/agents` shows live agents with model names. Use selection and Ctrl+X to
  stop an agent. The status line counts active subagents when enabled.

### Definitions

Read `agents/*.md` in the config root and extra agent paths. The body provides
the agent prompt. `name` defaults to the filename; `description` and
`display_name` describe the agent. `model`, `thinking`, and `max_turns` set
its defaults. `tools` names a list or comma-separated set; skip unknown names
with a warning. A named `codemode` or `*` can grant scripts to a subagent.
`skills` selects skills to load or disables them with `false`. `prompt_mode`
controls replacement versus append. `enabled: false` disables the definition.
Configure display names with `agentNames`, or use the built-in name list.

## Checks, scope, and finishing

### Hooks

Global `hooks.json` uses Claude Code's event and matcher structure. On each
hook invocation pass a JSON description on stdin. Tool names and argument
aliases match the Claude Code hook conventions where mapped. Stop a hook that
exceeds its timeout and ignore its output.

- SessionStart and UserPromptSubmit can add context. PreToolUse can refuse or
  rewrite the input. PostToolUse can add context after the result. Stop can
  continue a run at most eight times in a row. PreCompact and SessionEnd are
  notifications. Headless runs execute hooks; subagents execute tool hooks.
- Project instruction files are text, not a source of hooks, settings, or MCP
  configuration. A project `Check:` command has a specific approval path.

### Completion gate

- At the start of new pending work capture a baseline. In a git repository it
  covers `HEAD`, a hash of `git diff HEAD`, and untracked paths with size and
  modification time. It also covers plan checkboxes. Outside a repository,
  use successful edits or writes, including nested calls, as the change signal.
  Retain the baseline across runs until pending work settles.
- When the main run would otherwise finish, after queued input and Stop hooks,
  fire the gate if work changed. A hook that halts the run doesn't fire it.
  Wait while subagents are active; the scheduler can fire the gate when the last
  child finishes even if no notification needs a parent run. Children never
  run the main gate independently.
- First check plan steps. Under the repository's `docs/plans/`, inspect each
  `### Task` section whose boxes changed. Require each step in that section
  checked or marked `Blocked:` with a reason. Open steps are injected with
  source `check`. This does not require an external check command or approval.
- Find the nearest applicable `Check:` line, using its first inline code span.
  Read it in the current working directory at gate time. A config-root global
  check needs no approval; a project check asks **Run and remember**, **Run
  once**, or **Don't run**. Remember only the exact command and resolved
  instruction file in `state.json`. **Don't run** skips it for the rest of
  the session; dismissal or free text skips the current prompt only. In
  `axon ask`, an unapproved project check is skipped as `not-approved`.
- Run an approved check using the bash environment and output-handling path,
  with a default timeout of 600 seconds. Esc cancels without injecting a
  failure. Save and show a pass, but don't send it to the model. Send a failure
  as injected context with command, exit information, and bounded output.
  Each failed check or open-steps report consumes one `check.maxAttempts`
  attempt (default three), independently of the Stop hook limit. On exhaustion,
  end the run and show a failing status until a later pass or directory switch.

- Observe bash launches and settlements and successful `edit`/`write` changes
  across the main session, scripts and subagents. Newly ticked run and capture
  steps in examined sections are classified against those observations. A run
  matches only the exact command line after hooks and before `bash.prefix`;
  prefixed outcomes count. Axon does not interpret shell syntax: a plan that
  names `false || true` can verify a hidden failure, so plans must expose it.
  Shell file changes are not observed. Plan files and the repository's
  `docs/evidence/` do not make evidence stale; captures check file metadata,
  not contents.
- Before the check, send at most one advisory for steps lacking evidence; it
  consumes no attempt. When changed work ends, save a bounded run record and
  emit `run_record`; show it beside check rows and include it in successful
  `axon ask --json` output. Host mode has no gate or record. RPC history and a
  resumed session's transcript do not show the record.

### Read-only mode, scope fence, and nudges

- `/ro` toggles read-only state live; `axon ask --ro` and `--ro=false` override
  session state. Persist the mode and deliver a coalesced note with the next
  request. The note alone does not start a run. Resume restores the mode;
  new and handoff sessions start normal. Children take the parent's mode at
  spawn or resume for that child run.
- Refuse `edit` and `write` before hooks and check again just before execution
  to catch a toggle during PreToolUse. PostToolUse sees a late refusal. Keep
  tools declared; apply refusal to nested calls too. Serialize bash calls in
  read-only mode and compare git snapshots to warn when files changed during a
  call. This is detection, not prevention; ignored files, non-git directories,
  and concurrent unrelated changes limit attribution. MCP and retrieval tools
  are not made read-only by the toggle.
- Derive a file-scope fence when a submitted prompt uniquely identifies a plan
  under its repo's `docs/plans/`, one task number, and a `Files:` line with code
  spans. Resolve paths from the repo top, removing line suffixes. A trailing
  slash includes descendants; glob patterns include per-segment wildcards and
  `**`. Always include the repository's plans directory. A prompt with a new
  fence replaces it; one without a fence does not clear it. A child derives
  its own fence, not its parent's. A resumed child can rebuild it from its
  original prompt.
- A successful `edit` or `write` outside the fence reminds the model to record
  a deviation, once per path per fence. The fence does not refuse calls, cover
  bash writes, or persist in the session log. Nested reminders reach the model
  with the codemode result.
- Count consecutive reads (`read`, `grep`, `find`, `ls`, `multi_grep`) and bash
  commands classified as read-only by the conservative shell allowlist. Use
  arguments after hook rewrites, including nested calls. A script wrapper,
  context recall, and subagent question/result bookkeeping do not reset the
  streak. Other non-read calls and run end reset it. Nudge at each multiple of
  `nudges.readOnlyStreak` (default 25, zero disables). Apply to main and
  edit-capable child agents, not read-only exploration definitions.

### Handoff

- `/handoff` takes optional instructions while idle and without running
  subagents. Ask the current model to summarize the next request's view into
  a handoff: goal, constraints, progress, blockers, decisions, next steps, and
  changed files. Include the last check report in the document. Save it next
  to the session log as `ID.handoff.md`. Cancel or return on request failure
  without replacing the session.
- Open a new session with the same model and thinking, injecting the document
  as its first context. With switching enabled, create it under the ordinary
  launch directory and move to the old working directory. Report a failed
  move. Without switching, open in the old working directory. Preserve the
  old session for resume and carry prompts queued during the request.

## Providers and models

- Developer sessions use the Soma client and authenticate against a Soma
  server. Axon discovers the available model routes using the authenticated
  connection. Provider protocol, model catalog, and token handling for their
  upstreams belong to Soma, not to Axon's model loop. See the RPC spec for
  explicit host configuration.
- During a Soma restart, discovery retries temporary outages within its
  30-second deadline. If Soma rejects inference before dispatch because it
  is shutting down, the Soma client waits for the server to return before
  resubmitting. This retry window lasts up to five minutes. Cancellation
  interrupts the wait. During an active run, the working indicator shows
  the restart and the Ctrl+C shortcut until the wait ends. The notice stays
  out of the transcript. Existing rules for interrupted replies still apply.
- `axon login SOMA_URL` uses OAuth with PKCE in a browser by default;
  `--device` uses the device flow and `--token` supplies a bearer token
  directly. Select a model (or pass `--model`) and write the connection only
  after validating the discovery and selection. The URL must be HTTP(S),
  without user info, query, or fragment.
- Use `provider/model` references. A resumed session normally restores its
  model and effort. Otherwise `settings.json` can override the model from
  login. `/model refresh` rediscovers the local catalog without restarting.
  `/model` lists all candidates, grouped by provider with enabled models
  first in each group. `/scoped` edits `enabledModels`, preserving the order
  of entries that remain selected. Ctrl+P outside panels cycles that list.
- `/effort` selects a thinking level supported by the model. Shift+Tab cycles
  supported levels and model selection restores its last used level. Known
  levels include `off`, `minimal`, `low`, `medium`, `high`, and `xhigh`.
  `showThinking` controls rendering of thinking blocks. Record provider
  usage and cost with each assistant result when available.

## Configuration and CLI

Use `AXON_HOME` or default to `~/.axon`. Shared `~/.agents` resources are
independent of this override. Do not write to the shared instruction or MCP files.

| Path under Axon home | Role |
|---|---|
| `connection.json` | Soma URL, bearer token, and selected default model; save with mode `0600`. |
| `settings.json` | Session defaults, tool options, thresholds, paths, and presentation. |
| `state.json` | Last-used model effort, session bookkeeping, and check approvals; update under a file lock. |
| `AGENTS.md`, `APPEND_SYSTEM.md` | Global instructions and appended prompt text. |
| `hooks.json`, `mcp.json` | Global hooks and MCP server entries. |
| `agents/`, `skills/`, `prompts/` | Definitions, skill files, and prompt templates. |
| `sessions/` | Directory-keyed session logs, blobs, and handoff documents. |

Skills are also read from `~/.agents/skills` and `.agents/skills` in the
session directory and its ancestors. Use `paths.skills`, `paths.agents`, and
`paths.prompts` for extra locations. A changed working directory does not
reload them. See the [configuration guide](../configuration.md) for examples.

### Headless and utility commands

- `axon ask` submits a prompt from arguments or stdin without the TUI.
  Completed reply text goes to stdout and progress to stderr. A partial reply
  that is retried must not leak into stdout. At idle, continue for subagent
  events, not background-job exits. Wait for subagents and a deferred finishing
  gate, but stop remaining shell jobs at exit.
- `--resume` accepts a session ID, path, or `last`. `--model` and `--effort`
  select model and thinking; `--ro` and repeatable `--image` change the input
  or mode. `--json` writes one object with `final_output`, `session_id`,
  `usage`, `tool_calls`, `elapsed_ms`, `check`, `read_only`, `read_calls`,
  `requests`, and `scripts`. Exit nonzero on failure; check exhaustion exits with status 3.
- `axon version` reports build information. `axon update` installs a new build with Go.
- See the [RPC spec](rpc.md) for `axon rpc [stdio]` and `axon guest`, and the
  [command reference](../commands.md#axon-attach) for `axon attach`.

## Telemetry

- Use W3C Trace Context for model runs, tools, retries, and subagent work. Each
  root run has a trace; children inherit the spawning tool span as parent.
  Assistant replies and tool results carry `traceId`, `spanId`, `parentSpanId`,
  and `elapsedMs` in the local log as applicable. `tool_nested` and `retry`
  add observability without changing the model's replay. Forward a W3C
  `traceparent` through the Soma request so a tracing server can correlate it.
- External telemetry is opt-in. If `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` or
  `OTEL_EXPORTER_OTLP_ENDPOINT` is configured, buffer spans for a run and
  export OTLP/HTTP JSON in an asynchronous batch at its end. Without an
  exporter there is no span batch or worker; no periodic flush is needed.
  `OTEL_EXPORTER_OTLP_HEADERS` accepts `key=value` pairs separated by commas.
  `OTEL_SERVICE_NAME` defaults to `axon`. Export has a two-second HTTP timeout;
  process exit affords a bounded wait for in-flight export.
- Export build information via `service.version` (short commit, `-dirty` when
  modified, or the build version). The run span includes working directory and
  outcome. Model and tool spans supply GenAI operation and usage attributes.
  Tool spans can include the first 300 bytes of the main input, including a
  shell command or path, result text byte count, and up to 200 bytes of the
  first error line. Treat exported telemetry and local logs as sensitive.

## Architecture and invariants

### One terminal, one session runtime

`runTerminal` opens a session client, then uses the same input loop, slash command table, transcript renderer, and panels for all modes. `sessionTarget` selects the connection. By default, `axon` is one process: it hosts the session runtime, listens on the session's Unix socket in `~/.axon/run`, and joins its own runtime over the in-memory transport. If a live process already hosts the session, the terminal attaches over its socket instead, so `axon attach SESSION_ID` and `axon --resume SESSION_ID` behave the same. `--direct` hosts the runtime without a socket. `--separate-host` spawns a detached `axon --headless` through `host.Ensure` and attaches over its socket, for users who want to leave the terminal at once. `axon --headless` hosts it on the socket without a terminal; `axon --headless --stdio` equals `axon rpc stdio`. `axon attach -- COMMAND` connects to the command's standard streams. No mode needs a central daemon.

Axon selects the [experimental Callosum backend](../callosum.md) only for `--callosum`. Its external workspace host owns execution and saved conversations. It never writes a Callosum conversation ID to Axon’s local last-session mapping. Axon links the public Go client, not the Callosum runtime or SQLite.

The terminal controller consumes a `terminalSession`, not a transport client. `openAxonSession` connects to Axon and completes the handshake before the controller receives the session. A switch uses the same opener. The adapter handles prompt image encoding and history page requests. The resume picker gets summaries and returns an opaque session ID; it never resolves log paths. Optional controls depend on the capabilities of the connected session, not on a backend name.

The runtime owns execution, recovery, queues, permissions, background jobs, and subagents. A terminal renders the initial snapshot and advances it with ordered events. It uses timers only for active animation. The runtime notifies terminals of changes instead of making them poll. A terminal talking to an older host can request a snapshot on attachment, at settlement, or when the user opens a panel.

Switching sessions opens the next client before releasing the previous one. A terminal attached to another process's session only disconnects when it leaves. Running work cannot move between processes, so a terminal that hosts its session leaves by one of two paths:

- **Stop** (a confirmed `/quit`, Ctrl+D, or double Ctrl+C, or `SIGTERM`): interrupt running work, which recovery records and never continues by itself, then exit. A quit that would stop work or end the session for other clients asks once first.
- **Release** (`/detach`, a switch, terminal lost, or taken over): the hub ends at the first moment it has no client and no work, decided on its own loop, so no operation can start between the check and the end. Until then the process serves it without a terminal and says so; a first Ctrl+C names what a second one would stop.

The idle grace period of every host counts the run, background commands, and subagents as work. Their ends wake the hub loop, which rearms the timer; nothing polls. `/detach` first waits in the terminal for running work, and `/new`, `/resume`, `/handoff`, and `/restart` refuse while it runs, so the work stays in view; a switch that races with new work releases the old runtime, which keeps serving in this process until it ends. A terminal that stops reading never blocks the runtime: the hub drops the stalled connection at its output limits, and the terminal rejoins its own runtime when it resumes. Background commands end with the process that hosts them. The terminal keeps only bounded rendered history. It pages in both directions using ordered positions and a row within a rendered group. Only the Axon adapter interprets positions as log byte offsets. The rendering budget in bytes is independent of the distance between positions.

| Path | Ownership |
|---|---|
| `cmd/axon` | CLI dispatch, the interactive event loop, and entry points for ask, RPC, guest, and attach. |
| `internal/app`, `internal/core` | Session assembly and scheduler; shared vocabulary and interfaces. |
| `internal/agent`, `internal/compact` | Model/tool loop, queue and call pipeline; model context and summary management. |
| `internal/session` | Append, replay, history pages, blobs, and recorded result lookup. |
| `internal/config`, `internal/prompt`, `internal/hooks` | Configuration and model discovery; prompt assembly and hook execution. |
| `internal/tools`, `internal/check`, `internal/background` | Workspace tools, scope and completion rules, job ownership. |
| `internal/codemode`, `internal/mcp`, `internal/fsearch` | Script execution, remote tools and authentication, indexed search. |
| `internal/agentdef` | Subagent definitions and their loading, without execution. |
| `internal/agentinfo` | Values that describe a subagent's run to a viewer, without execution. |
| `internal/subagent` | Child execution, slots, questions, and result ownership. |
| `internal/tui`, `internal/attach`, `internal/highlight`, `internal/mermaid` | Terminal view and editor, attachments, and rendering. |
| `internal/terminalapi` | Session snapshots, ordered events and control results shared by the terminal and RPC adapter. |
| `internal/rpc`, `internal/guest` | RPC transport and guest bridge. |
| `internal/trace` | Trace context and export. |

### Runtime invariants

- **Idle is silent.** Goroutines block on a channel or read. Do not introduce
  an idle ticker, sleep loop, or polling read. Active tasks can have timers
  tied to their lifetime. The interactive driver releases unused heap back
  to the system after startup and on return to idle.
- **Bounded transcript.** Live ring and retained pages share 5,000 rendered
  lines and 4 MiB. Older history pages target at most 400 lines and 1 MiB.
  Avoid duplicate retained rows and unbounded model or presentation mirrors.
  The quiet and detailed views share the ring: a line carries its view in its
  metadata, and no row is rendered twice.
  Keep no source or per-message UI object for finished output in the ring.
  Re-render persisted entries only when loading history, including after
  eviction. A frame touches visible rows and the prompt area, and writes
  changed rows after an event, key, or resize.
- **Separate requests from view ownership.** Background work signals the
  interactive loop; the loop owns UI state and painting. `axon attach` has
  its own driver.
- **Prepare, start, close.** `app.Open` owns session assembly. `Prepare` can
  be deferred until after the first frame; it builds the toolset and prompt
  once, without starting MCP connections. `Start` injects SessionStart hook
  context. Idempotent `Close` stops children, runs SessionEnd, and closes
  jobs, MCP, and fsearch. Cancel UI-owned pending lookups on replacement.
- **One scheduler.** Interactive and ask drivers report run-end and subagent
  wake events to the session scheduler. When idle, react to allowed queued
  sources before firing a gate waiting for children. Interactive honors pending
  user input first and reacts to both jobs and subagents. Ask reacts only to
  subagents at idle; an exit delivered during an active run can still reach it.
  Do not let a post-run job notification keep ask's finishing gate pending.
- **Stable call context.** The reply directory travels with the call. Keep
  tool selection and descriptions stable and sorted for the request prefix.
  An exclusive call, same-file ordering, and cancellation must remain correct
  regardless of whether a caller came from the model or a script.

### Lifecycle ownership

- MCP connection, discovery, and authentication state are independent of one
  another. Keep snapshot reads nonblocking during server I/O. Preserve successful
  discovery across ordinary disconnects. Session shutdown retires transports;
  never bring a closed session's connection back to life from a late call.
- Attach subagent result waiters to a run, not to the child ID alone. Resume
  installs a successor run without redirecting old waiters or letting an old
  cancellation stop the successor. Retain the finished result for waiting
  callers, and preserve the original run's metadata if the last waiter leaves
  without consuming it. A parent question can wake a waiter without consuming
  the result or completing the run. Release the execution slot for the question,
  settle the question once, and reacquire a slot to continue.
- Background job completion, output draining, and process-group ownership are
  independent. Completion can proceed after a short grace period on shell exit.
  Cleanup waits for both completion and reader shutdown to release the tail;
  retain safe process-group ownership until release is verified or the manager
  shuts down. Record completion and notification at most once.

### Dependencies

The module is `github.com/cheetahbyte/axon`, with Go 1.27. The standard library
owns terminal orchestration and transports with these direct modules in `go.mod`:

| Direct module | Use |
|---|---|
| `golang.org/x/term`, `golang.org/x/sys` | Terminal and platform operations. |
| `github.com/rivo/uniseg` | Unicode display width and grapheme handling. |
| `go.starlark.net` | Native Starlark interpreter. |
| `github.com/cheetahbyte/soma` | Root module for model access. |
| `github.com/AlexanderGrooff/mermaid-ascii` | Mermaid terminal diagrams. |

Indirect modules in `go.mod` are `github.com/clipperhouse/uax29/v2`,
`github.com/elliotchance/orderedmap/v2`, `github.com/gookit/color`,
`github.com/mattn/go-runewidth`, `github.com/sirupsen/logrus`, and
`github.com/xo/terminfo`. Dependency-policy deviations require an owner decision.

## Testing

Run `./scripts/check.sh` before committing. Use unit tests for subtle pure logic:
edit matching, truncation, streaming Markdown, log replay, check parsing, plan
checkbox comparisons, task and file-fence matching, and shell-read classification.
Use a temporary `AXON_HOME` and reach nothing beyond localhost. Exercise terminal
behavior manually where needed. Budget scripts check the idle footprint, idle CPU,
cold prompt, resume paint, and binary size without requiring a paid API.

## Decisions

- 2026-11-13 — Use fullscreen output over bounded rendered rows, replacing inline output, for cheap event-driven frames.
- 2026-11-13 — Use headless Claude Code for subscriptions instead of an undocumented relay; local providers were later replaced by Soma.
- 2026-11-15 — Use native Starlark in codemode instead of QuickJS/WASM on wazero, to keep one Go binary and drop the Wasm engine.
- 2026-11-15 — Require approval for a project check by file and exact command, making it the exception to global-only executable configuration.
- 2026-11-16 — Share the tool-call pipeline and session scheduler so nested calls and headless runs follow the same invariants as interactive runs.
- 2026-11-17 — Keep focused unit tests and manual terminal checks instead of the end-to-end suite.
- 2026-11-20 — Make rendered fetch an explicit Kitesurf choice, keeping direct fetch the default and avoiding a local browser dependency.
- 2026-11-26 — Page persisted history by offset to keep prompt paint independent of total log size.
- 2026-11-26 — Use `mermaid-ascii` in a bounded helper instead of owning diagram layout.
- 2026-11-27 — Expose MCP only through codemode and connect in the interactive background; replace the model-facing `mcp` tool, direct/deferred exposure, and lazy interactive connect for a stable prompt and visible startup failures.
- 2026-12-06 — Route inference through Soma instead of Axon's local provider implementations, centralizing provider handling.
- 2026-12-07 — Add explicit isolated RPC host configuration so an application can use the loop without inheriting developer resources.
- 2026-12-09 — Replace the no-nesting rule with opt-in, one-level foreground delegation to keep worker ownership and concurrency bounded.
- 2026-12-10 — Add one-shot `/btw` without a session thread so a side question doesn't alter the main conversation.
- 2026-12-10 — Show /btw in a panel above the input instead of the transcript; the answer is not kept after the panel closes.
- 2026-12-10 — Enter runs commands with optional arguments; `/cd` and `/btw` complete instead because they are normally followed by arguments (`c35d92b`).
- 2026-12-10 — Group consecutive tools, distinguish dim `·` narration from unmarked answers, use green/red `▸` tool markers, and quiet passing checks to reduce transcript noise (`cfe2c7e`).
- 2026-12-12 — Make the transcript quiet by default: collapse finished tool calls into one activity row, keep edits and unresolved failures, end a run with its known outcome, and let Ctrl+O switch to every call, failure, and run statistic. Both views live in the same bounded ring, marked per line, so switching renders nothing again.
- 2026-12-10 — Open `/tasks` even when empty, so the command always goes to its panel (`8027d7f`).
- 2026-12-10 — Retain the hand-written MCP client after trying the official Go SDK: 484 fewer source lines did not justify 2.6 MB more binary, eight modules, and loss of the stderr tail (`94302d4`).
- 2026-12-16 — Host the session in the `axon` process by default, on its Unix socket, instead of spawning a per-session `axon host`, so one terminal is one process. Detach waits for running work because work cannot migrate between processes and recovery never continues it automatically. Leaving any other way than a confirmed quit releases the runtime, which keeps the process alive while it has work or clients; `--separate-host` keeps the old detached host for leaving at once.
- 2026-12-10 — Remove the interactive Glia/Crumble remote mode (Run on menu, remote worktrees, rescue, previews); keep `axon rpc`, `axon guest`, `axon attach`; 'Run on: Local' stays as a static label.
