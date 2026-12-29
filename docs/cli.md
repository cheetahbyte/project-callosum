# CLI and workflows

Command-line usage and workflow reference for Project Callosum. For quick setup, see the [README](../README.md); for design principles and target architecture, see [Architecture](architecture.md).

## Terminal

With Go 1.27 or newer, run `mise run cli:install` or `./scripts/install-cli.sh` from the repository root to install `~/.local/bin/callosum` on macOS or Linux. No sudo required. Put `~/.local/bin` on your PATH (fish: `fish_add_path --prepend ~/.local/bin`) and run `callosum --help`. Repeat after pulling updates. This does not update the Mac app or [managed server](managed-hosting.md).

To build and test in the checkout instead:

```sh
go build ./cmd/callosum
./callosum --help
go test ./...
```

Connect this computer to your Soma account once:

```sh
./callosum soma connect https://soma.example
```

Open the printed page, check the code and approve. The token is limited to inference and stays in `CALLOSUM_HOME`. New work uses your Soma account's default model and effort; `./callosum soma use --effort high UPSTREAM MODEL` chooses others for this computer and `use --account-default` returns to them. `soma status` shows the connection and `soma disconnect` revokes it. A limited token cannot read provider usage. This needs a Soma server that supports limited tokens.

To configure Soma by hand instead, set `SOMA_URL` to your Soma endpoint (HTTPS except on loopback), `SOMA_UPSTREAM` and `SOMA_MODEL` to your target, and provide your existing credential through the `SOMA_TOKEN` environment variable, not a command-line flag.

With just a connection, or the endpoint and token, `./callosum models --json` queries Soma without sending a prompt. The [version 1 catalog](specs/0002-configuration-and-models.md#model-discovery-0045) lists upstreams, model IDs and supported efforts. Check `error` for a failed lookup and `failures` for unavailable upstreams, even on exit status zero.

Those environment values are defaults; set `CALLOSUM_EFFORT` to supply the default reasoning effort. Defaults can also live in files: `endpoint`, `upstream`, `model` and `effort` in `$CALLOSUM_HOME/config.toml` (default `~/.callosum/config.toml`), and `model` and `effort` only in a workspace's `.callosum/config.toml`. `--model` and `--effort` (`default`, `off`, `minimal`, `low`, `medium`, `high`, `xhigh`) choose for one run or session; the order is command line, a model chosen with `soma use`, environment, project file, user file, Soma account default. A project file cannot set the endpoint, upstream or token. An effort the model does not support is refused, never replaced. `./callosum config` shows what is in effect and where each value comes from, without the token. In the terminal, `/model` and `/effort` show the current settings. Use `/model chatgpt/gpt-6.2-sol` or `/model NAME` for the next turn in the **same conversation**, and `/effort LEVEL` for reasoning effort. Changing models does not interrupt an active run. A handoff is a separate, explicit action. See [configuration](specs/0002-configuration-and-models.md#configuration-and-model-selection-0027).

Skills are reusable instructions in `NAME/SKILL.md` files (with `name` and `description` frontmatter) in `.agents/skills` of the current directory or in `~/.agents/skills`. `./callosum skills`, or `/skills` in a session, lists them offline; when both directories have a skill of the same name, yours is used and the project copy is shown as `shadowed_by=user`. A skill is sent only when you name it: `--skill NAME` (up to four times) or `/skill NAME PROMPT` adds it to that one agent run's system prompt as labeled, untrusted instructions. It changes no tools, nothing else in its directory is read or run, it counts toward `--max-context-bytes`, is never saved and is not sent again unless named again. An unknown or unusable skill refuses the run before anything is sent ([spec 0028](specs/0002-configuration-and-models.md#skills-0028)).

Saved chats use the runtime for the checkout. The Mac app prepares the local assistant runtime at launch and starts a missing local host before sending. The runtime reads the Soma settings. For a terminal-only setup, run `./callosum host serve` in the checkout in a separate terminal, or use the [background service](background-services.md). Then send a message:

```sh
./callosum 'prompt'
```

Closing a client detaches from the reply. Use `./callosum host attach RUN_ID` to follow it again. Stop in the app, Ctrl-C during a chat reply or `./callosum host cancel RUN_ID` explicitly cancels the turn. Stopping the runtime interrupts its work.

A **coding session** is a normal project chat. You can start one directly without assigning work to an assistant. From a registered Git project, run these in separate terminals to work in parallel:

```sh
./callosum --name Notes --worktree --branch release/notes -- 'Draft release notes'
./callosum --name Build --worktree --branch release/build -- 'Check the build'
./callosum read threads
```

Open either chat in the project sidebar, including a chat started by your assistant. From the CLI, use the `workspace` and `id` returned by `read threads` to resume inside the right checkout. Stopping a reply does not delete the conversation. `--revision` chooses the starting commit for a new worktree; omit `--branch` for a detached checkout.

In the Mac app, use the [new chat destination picker](specs/0008-computers-and-workspaces.md#chat-destination-0097) to choose the runtime that owns the chat and the Computer that runs its tools. **Settings → New chats** saves a global default and project overrides. A [paired Mac mini](computers.md#using-a-mac-mini-for-a-chat) can run tools without hosting the conversation.

For an existing paired workspace, save a role with `callosum project machine testing COMPUTER/WORKSPACE`, then start with `callosum --machine testing 'Test the build'`. A saved chat keeps the resolved target, not a moving role. A disconnected target is refused rather than replaced with local tools. Do not combine a paired target with local worktree creation.

An ordinary prompt is an agent run in the current directory, its workspace, with all local tools (see [local tools](#local-tools) below). It streams the answer and saves the conversation. Copy the ID printed to stderr as `conversation=...` (use only the value after `=`). From the same workspace directory, list saved conversations or show one without contacting Soma or providing credentials:

```sh
./callosum resume
./callosum resume "$id"
```

Replace `"$id"` with the conversation ID, or set `id` to that value. To send a follow-up, use the same workspace and Soma endpoint. Without explicit overrides, the conversation keeps its last upstream and model. To switch, use `./callosum --upstream chatgpt --model gpt-6.2-sol resume "$id" 'Review the latest change'`. The selected upstream receives the conversation context, so choose one you trust. To choose a model on a hosted start, put the flags after `host start`.

```sh
./callosum resume "$id" 'follow-up prompt'
```

Continuing starts a new agent run, with the same local tools as any prompt and every earlier turn as context. Non-completed turns carry a Callosum ending note. Nothing from an earlier run runs again.

Durable work flags apply to a new prompt, a follow-up or a handoff (below):

- `--retain-context` saves the run's replies, tool arguments and results in the transcript so a later continuation can send them again. Without it, earlier calls are represented by a safe summary. Operational history never stores those payloads.
- `--request-id ID` deduplicates a resend of the same target and prompt. The CLI reports the original run without sending anything; it exits 0 if that run completed, 1 otherwise. A different target or prompt with the same ID is rejected. The default ID is random.
- `--max-context-bytes N` caps rebuilt context, including the new prompt and any labeled project guidance or skills (1–262144 bytes, default 262144). When the context would exceed it, Callosum masks older large tool results (below). If that is not enough, the input is refused before a run is accepted or a request is sent. Nothing is compacted or summarized, and prompts, steering and answers are never cut.

To see how close a conversation is to that cap, without contacting Soma or providing credentials:

```sh
./callosum resume --context "$id"
```

It prints `context_bytes=` (what a continuation sends for the earlier turns), `limit=` (`--max-context-bytes` if given), `headroom=` (the largest prompt that still fits without project guidance) and how many tool results are masked, then one line per turn with its outcome, bytes, `mode=retained` or `mode=summary`, its number of calls with an unknown effect and its masked results. When the earlier turns are at or over the limit, it says how many results the next continuation would mask and the headroom after that. It shows no prompt, answer or payload text.

Masking is automatic and happens only under that pressure. Before a model request whose context exceeds the limit, Callosum replaces older tool results of at least 2048 bytes, oldest first, with one line each that names the tool, the original size and a handle, until the context is at most three quarters of the limit. It prints `context_masked request=... results=K bytes=B context_bytes=N limit=L headroom=H` on stderr. Results the model has not answered yet are masked only when masking older ones is not enough, in call order and only as far as needed to fit, and only for output a tool handler produced, never for recalled pages, delegation results or refusal markers; if the request still does not fit, the run fails with a limit before that request is recorded or sent. Prompts are never masked, nor are steering, answers, tool calls or the notes for calls whose effect is unknown. From then on the model is offered `context_recall`, which returns a masked original in pages of at most 16384 bytes; it reads only that conversation's own saved context, never the workspace, and is offered even in a text-only run. The handle is the operation ID shown by `history RUN_ID`, which marks the call with `masked_by=`. A masked result stays masked in later requests and runs of the conversation, so the sent prefix stays stable; the stored original is never changed. No model request is added and nothing is summarized. A conversation that stays within the limit is sent exactly as before, without the tool. After a run without `--retain-context` ends there is nothing to recall: its turn is sent as a summary, as always.

When a conversation no longer fits even with its older results masked, or you want to start afresh from where it ended, hand it off to a new conversation:

```sh
./callosum handoff "$id" 'next prompt'
```

The new conversation's first request is a handoff record of `"$id"`, then the prompt. The record quotes every earlier prompt and delivered steering message, lists each turn's safe tool record (tool, state, changed path or exit code, and the unknown-effect warning) and quotes the latest answer. It omits other answers, tool arguments, tool results and file contents, even for runs saved with `--retain-context`, and says so. It is stored with the new run, so continuing the new conversation sends the same record again. Callosum checks the record, prompt and any labeled project guidance against `--max-context-bytes` and refuses, with the size of each part, rather than cut anything. The earlier conversation is left as it was and can still be continued. A handoff is refused while that conversation is working or runs it delegated have not settled. It takes the durable work flags and, like any prompt, is an agent run with all local tools. stderr shows `handoff_of=`, and `history RUN_ID` shows `handoff_of=` for the new conversation's runs.

Prompts and answers are stored locally as plaintext in a SQLite database until explicitly removed, under the absolute directory `CALLOSUM_HOME` (default `~/.callosum`). Avoid saving sensitive prompts or replies. Use `--ephemeral` to skip local history; it rejects the three flags above. Soma and the upstream provider may still retain data.

```sh
./callosum --ephemeral 'prompt'
# Agent turns have no time limit by default. To set one explicitly:
./callosum --ephemeral --timeout 5m 'prompt'
```

Agent runs, including delegated work, have no default cap on total model requests or tool calls. There is no separate limit on the number of calls in one reply. To cap the root run, set `--max-requests N` or `--max-calls N` to a positive integer. Without caps, a loop can incur costs until stopped or timed out. A run that needs to exceed either limit fails with the limit named, before starting the batch. `--timeout` bounds the run and everything it delegates. A shell command runs in the foreground for up to its `timeout_seconds` (default 30, at most 1800) and never past `--timeout`; while it runs, stderr shows `phase=running elapsed=...` every 30 s, then the actual exit status. A program that starts a run can ask for [live previews](specs/0011-clients.md#live-reply-activity-0076) of its commands and output. Long output keeps its start and end. Interrupting stops the command but does not undo its effects. The `shell` tool does not run commands in the background; the interactive session offers separate, user-started jobs. See [run budgets and long checks](specs/0001-execution-and-recovery.md#run-budgets-and-long-checks-0026) for every limit.

In your assistant chat, try: “Start a coding chat in Atlas to review this release. Have the coding agent delegate packaging to a lead, and have the lead assign a worker to check the installer.” The assistant can start work in assigned projects. The lead and worker belong to the same coding chat, not separate top-level sessions. Results return to each direct parent and the completed chat reports back to your assistant.

A local durable coding run can delegate a check with the `delegate` tool. Use `role: "lead"` for a child that may delegate to workers, or `role: "worker"` (the default) for a leaf. The older `allow_delegation` boolean remains compatible; conflicting role choices are refused. The child is a full agent with the default coding tools in the same workspace; it receives the brief but not the parent’s skills or MCP attachment. It may delegate one more level only if its parent allowed it. The whole tree shares the limits in [delegation](specs/0001-execution-and-recovery.md#delegation-0014).

Without `--ephemeral`, a run also saves a work history: model requests with reported usage, tool operations with their dispatch decision and outcome, changed paths, and SHA-256 digests and sizes of changed files. It stores no tool arguments, file contents, shell commands or output. New runs record no grant. Runs saved before [trusted agents](adr/0011-trusted-agents.md) keep their stored grant and per-operation decisions, including `denied`, and `history` shows them as legacy records (a `legacy_grant ID mode=...` line, and `legacy_grant=` on its operations and child links). The run line shows `tools=agent` for an agent run and `tools=none` for a text-only run. Each run prints `run=...` on stderr. Inspect a run, or the runs that changed a file in this workspace, without contacting Soma:

```sh
./callosum history "$run"
./callosum history --path README.md
```

Programs such as the [desktop app](../apps/desktop/README.md) read the same saved work as one JSON object with a `version` field: `callosum read conversations`, `read conversation ID` (full turns, newlines intact), `read run RUN_ID`, `read changes PATH` or `read timeline` (the runs of this directory across its conversations, newest first). A failure prints to stderr only and exits non-zero. See [the ADE spec](specs/0011-clients.md#native-desktop-ade-0022).

Three more JSON reads work without a model connection:

- `callosum read today` lists waiting questions, active work and up to 50 outcomes from the last seven days.
- `callosum read feedback` lists roadblocks reported with `report_feedback`. Pass an absolute workspace path to filter, for example `callosum read feedback "$PWD"`. Only `problem` is required on a report. Saved reports link to the originating work; ephemeral runs do not save reports.
- `callosum read workspace-cleanup` inspects Git worktrees. It never removes files or branches. The preview doesn't contact GitHub. The host can check squash merges if enabled.

## Automatic workspace cleanup

Cleanup is off by default. From the project repository:

```sh
callosum workspace create --branch feature/sidebar
callosum read workspace-cleanup
callosum workspace cleanup enable --target main --grace 24h
```

Leave the local runtime host running. Only named worktrees Callosum recorded creating with their branches can qualify. The grace period starts when the host verifies the merge and finds the checkout idle and clean. Opening a managed terminal or missing more than five minutes of automatic checks restarts the countdown. Retirement preserves the checkout for recovery. It doesn't reclaim the disk space. Local branch deletion is a separate `--delete-branch` option on `enable`. Remote branches aren't changed.

Use `workspace cleanup keep PATH` to protect a checkout, `workspace cleanup release PATH` to allow a fresh grace period, or `workspace cleanup disable` to stop automatic cleanup in this repository. `read workspace-cleanup` shows retirement records; use `workspace cleanup restore RETIREMENT_ID` to move a preserved checkout back to its original path if available.

For GitHub squash merges add `--github` to `enable`. This permits the host to send repository and commit identifiers to GitHub using `GH_TOKEN`, `GITHUB_TOKEN` or an authenticated `gh` installation. The local branch tip must match the merged PR head, the base must match the chosen repository and branch, and the result must be reachable locally. GitHub doesn't return the merge method directly; the check uses its signature and parent history. Missing or ambiguous evidence keeps the checkout.

## Independent checkouts

To give a second assignment its own checkout while an agent works in this one, run `callosum workspace create [--revision REV]` in a Git repository. It adds a clean, detached linked worktree at that commit in `workspaces/` of `CALLOSUM_HOME` and prints `{"version":1,"path":…,"base":…,"source":…}`. It creates no branch or commit, runs no repository hooks and leaves this checkout unchanged. Run agents in the new checkout. Callosum never removes it; use `git worktree remove PATH`. The desktop app's New Checkout button does the same and opens the new checkout. See [spec 0035](specs/0008-computers-and-workspaces.md#parallel-checkouts-0035).

Before accepting a durable prompt, Callosum reports newly recovered runs as `interrupted` or `stopped` (if cancellation was accepted). An operation with `effect=unknown` may have taken effect; verify before retrying. Recovery never reruns, retries or resumes anything.

While a durable run is working, ask its agent an unrelated text-only question from another terminal in the same workspace, with the same Soma settings:

```sh
./callosum ask "$run" 'question'
```

The answer is a separate run in a new conversation, attributed to the same agent and shown as `side_of=` in `history`. It sends only the question and neither waits for nor changes that work. It is a text-only interaction, not an agent run, so it offers no tools. Callosum refuses to ask a run that finished or whose process is gone. `ask` accepts `--request-id`, `--timeout`, `--model` and `--effort`. Interrupting it cancels just the answer.

An ordinary `resume "$conversation" 'message'` while that conversation's run is live is a contextual follow-up, never a correction. It is answered the same way, as a separate text-only run without tools (`side_kind=follow_up`), but the model also receives a bounded snapshot of the live work as committed at acceptance: earlier turns, the objective, steering and progress metadata. The snapshot holds no tool arguments, results, file contents, command output or live reply text. Retention, budget, `--skill` and `--mcp-server` flags are refused while the run is live.

To keep asking about that snapshot, resume the **side conversation ID** returned by the contextual follow-up. Later turns stay text-only and keep the original snapshot, even after the parent run ends. They never enter the parent's transcript.

To correct the live work, steer it explicitly:

```sh
./callosum steer "$run" 'use the staging config instead'
```

`steer` records the message without contacting a model and reports what is in flight (`in_flight=request`, `operation:...` or `none`). The run sends pending steering, in order, with its next model request. A tool call from a reply that predates pending steering is not started, and such a final reply cannot complete the run; a request or tool already in flight finishes first. Steering never changes tools, model or limits. If the run ends first, its pending steering stays `undelivered` and is never sent. `history RUN_ID` lists steering states; `resume ID` shows the messages.

`history RUN_ID` shows derived call states (`confirmed`, `unknown`, `not_started`, `refused`), `live=`, `follows=` (the previous run), and any recorded recovery decision. A run with neither a terminal outcome nor a recovery decision shows as an `"incomplete record"`. Inspection does not record recovery.

## Assistant instructions, memory and avatar

Each assistant has two [Markdown files](specs/0009-assistants.md#assistant-files-0070) in `$CALLOSUM_HOME/assistant-chats/ASSISTANT_ID/` (normally under `~/.callosum`): `SOUL.md` holds its description and standing instructions, `MEMORY.md` what it should remember, up to 32,000 characters. Ask the assistant in its main chat to remember or forget a fact, or to change its standing instructions. It can edit these files with its ordinary workspace tools. You can also edit them with any editor; the next turn uses the new text. To forget something, delete it from the file. Earlier prompts and backups may still contain it. Anyone who can edit these files can influence the assistant.

```fish
./callosum assistant remember reviewer 'Prefer small, focused changes.'  # appends
./callosum assistant memory-path reviewer
./callosum assistant migrate-files  # once, for assistants from an earlier version
```

Keep the `SOUL.md` header with `version: 1`, `name` and `description`. Changing `name` there does not rename the assistant. A missing or invalid file refuses the turn and names the file to repair.

Ask “Change your avatar to a fluffy green sprout” in the assistant’s main chat and it can edit `avatar.json` in the same folder. Ask “Show me an avatar idea” to preview without saving; click **Apply** if you like it. You can also edit the JSON file yourself, for example `{"shape":"sprout","material":"fluffy","color":"#10b981"}`. An invalid edit keeps the last valid look and shows what needs fixing. Removing `avatar.json` restores the default look. Existing selected avatars move from SQLite the first time Callosum reads them.

An assistant from before these files cannot take turns until `migrate-files` has run. It merges the assistant's notes, including those of single responsibilities, into `MEMORY.md`. It never overwrites a different file and leaves old note files in place. `CALLOSUM_MEMORY_DIR` is no longer used afterwards.

## Assistant check-ins and inbox

Create a named assistant and assign it a responsibility in this workspace:

```sh
./callosum assistant create reviewer
./callosum assistant assign reviewer 'Check the project for regressions'
```

Use the printed responsibility ID to start work now or schedule one check-in:

```sh
./callosum assistant trigger "$responsibility"
./callosum assistant schedule --trigger-id "$trigger" --at "$due" --start-within 30s --timeout 5m "$responsibility"
./callosum assistant inbox
```

Set `responsibility` to the printed ID, `trigger` to a unique trigger ID and `due` to an RFC3339 time. Scheduling waits in the foreground for one due time; keep the process alive. Losing or cancelling it before dispatch leaves no timer, and missed windows or busy workspaces are not retried. A check-in starts a saved agent run with local tools and may incur model usage; it needs the Soma settings above. The timeout bounds the run, not the wait. See [check-ins](specs/0009-assistants.md#assistant-check-ins-0037).

The inbox is a checkout-scoped, offline view of the latest recorded trigger per responsibility. Use its run and conversation IDs with `history` and `resume` to inspect saved results without another model call; `assistant status reviewer` shows that assistant's responsibilities and triggers. The [ADE inbox](specs/0011-clients.md#ade-inbox-0039) is proposed, including a JSON read interface and desktop navigation.

Use `./callosum assistant remove reviewer` to archive the assistant without contacting a model. First end its responsibilities from their respective checkouts, detach it from its projects, and let active work finish or stop it. A successful removal exits 0 and hides the assistant from active listings. Its name stays reserved, and its notes and work history remain. See [assistant removal](specs/0009-assistants.md#assistant-removal-0055).

Use `./callosum assistant ask ada "What would you try instead?"` to follow up by name when ada has exactly one active responsibility in this checkout. If several match, choose one with `./callosum assistant followup RESPONSIBILITY_ID "What would you try instead?"`. Neither command redirects a live run.

From the responsibility's Git checkout, run `./callosum assistant on-commit --timeout 5m "$responsibility"` to investigate local HEAD changes. The foreground watcher prints `status=watching head=HASH` on stderr after taking its baseline. It does not replay earlier commits or retry busy or refused work. It samples HEAD, not file edits, and skips changes that accumulate during its own investigation. The run uses normal coding tools and model settings; the decision is saved as its ordinary reply. Ctrl-C stops the watcher and cancels any investigation it owns. See [change-driven investigations](specs/0009-assistants.md#investigate-changes-0041).

`callosum read decision RUN_ID` reads one completed, attributed assistant run by its full ID in this checkout. It returns versioned JSON with a decision only when the saved final answer is at most 4096 bytes and contains exactly four nonempty lines in order: `Finding: ...`, `Evidence: ...`, `Recommendation: ...`, `Alternative: ...`. Otherwise it reports `available: false`; use the conversation to read the ordinary reply. Older runs without a separately saved final reply also report unavailable. The read never starts work or acts on the recommendation. See [spec 0041](specs/0009-assistants.md#investigate-changes-0041).

## Investigate build failures

In the responsibility’s checkout, register a rule for either of two sources:

```sh
./callosum assistant on-event --source ci --source job --kind build.failed "$responsibility"
./callosum assistant event-rules
./callosum assistant events --limit 20
```

Each match starts an investigation with the assigned assistant’s local tools and your model settings. Register only trusted sources: a sender with a signing secret can start real work that costs tokens. An optional `--subject TEXT` matches exactly. `assistant remove-event-rule RULE_ID` prevents future admissions without cancelling work already accepted.

**Local builds.** Run `./callosum assistant watch-build JOB_ID` for a host-owned job started with a request ID. This foreground watcher waits for the recorded exit. Only a nonzero exit sends `build.failed` from `job`, with the request ID as subject and the job ID as its deduplication key. It never reruns the command.

**Signed webhooks.** No port opens by default. In the same checkout, pipe a private JSON array of registrations to the foreground listener. Each item has `name` (for example `ci`) and `secret` (a unique random signing key of at least 16 bytes). Store it outside your checkout, not in command arguments or project settings.

```sh
./callosum assistant listen-events --listen 127.0.0.1:8787 --sources-stdin < "$HOME/.config/callosum/webhooks.json"
```

POST to `http://127.0.0.1:8787/events/ci` from a local sender. Example body: `{"kind":"build.failed","subject":"main","key":"build-42","summary":"Test suite failed"}`. Set `X-Callosum-Timestamp` to Unix seconds and `X-Callosum-Signature` to hex HMAC-SHA256 of the timestamp, a literal `.` and the exact body bytes, keyed by the secret. Requests expire after five minutes. Maximum body size: 16 KiB. Do not send secrets in the payload. The listener waits for investigations to finish and returns dispositions, never assistant answers. Check the `dispositions` array even on HTTP 200: `refused` means no investigation started. A sender disconnect does not cancel accepted work.

`assistant events` shows delivery history. Use `read conversation CONVERSATION_ID` to read a saved result. Redelivering the same event to an already started rule doesn't start another run. Busy work is not automatically retried. Ctrl-C stops the listener or watcher and its current investigations. See [event triggers](specs/0006-automation-and-jobs.md#external-triggers-0095).

## Schedule one command

Run a [one-shot check](specs/0006-automation-and-jobs.md#scheduled-one-shot-command-0015) without a model. For example, in Fish on macOS, from a Git checkout:

```fish
set due (date -u -v+1M '+%Y-%m-%dT%H:%M:%SZ')
./callosum automation run --request-id "check-$due" --at "$due" --start-within 30s --timeout 5m --cwd "$PWD" -- /usr/bin/git diff --check
```

Keep the foreground process alive. It launches the exact arguments as your OS user with an empty environment and closed stdin. The directory is not a sandbox. If the start window passes or the workspace is busy at dispatch, nothing runs. Repeating the same command with the same request ID and timestamp reports the original run without launching again.

Use `./callosum history RUN_ID` to inspect the outcome offline. History keeps a command fingerprint, not arguments or output. If the owner dies after recording launch intent, check for possible effects before scheduling another run. Recovery never replays the command.

## Files in replies

Ask a saved chat to “attach the screenshot to your reply” or “return the PDF here.” The agent can use `attach_file` with a workspace-relative path such as `demo-1635.png`. On a selected Computer the path refers to its advertised workspace, not a path on the Mac viewing the chat. The owning runtime saves a copy at attachment time. Moving or deleting the original does not revoke that copy.

A reply can carry up to ten nonempty regular files, each up to 20 MiB. `callosum read conversation ID` lists reply files under `outputs`, separate from `attachments` sent with the prompt. A filename printed in a reply isn't a saved file. Ephemeral and text-only turns cannot attach files. See [returning files from a Computer](computers.md#return-a-file-to-chat).

## Local tools

Every prompt, `resume ID 'follow-up'` continuation, `handoff` and `--ephemeral` prompt is an agent run in the current directory with all local tools: `list`, `read`, `find`, `grep`, `code`, `write`, `edit` and `shell`. [Code Mode](specs/0003-tools-and-integrations.md#code-mode-0029) runs bounded Starlark scripts over the read-only workspace tools and returns only what the script prints. No flag enables them and no prompt approves a call: Callosum trusts its agents ([trusted agents](adr/0011-trusted-agents.md)). The former `--read-only`, `--allow-write` and `--allow-native` flags are unknown flags and a usage error. Run Callosum from the directory you want it to work in (adjust the path to the binary as needed):

```sh
./callosum --ephemeral 'Run the project tests and fix the first failure'
```

File tools take paths relative to the workspace; an absolute path or one that leaves the workspace is rejected as an invalid argument. `find` matches file names and `grep` matches lines of text files with RE2 regular expressions; both run in-process, follow no symlinks, skip `.git`, `node_modules` and similar directories, and stop after 10 seconds, 50,000 entries or 64 MiB read, saying so in the result. **File changes persist even with `--ephemeral`.**

One Callosum agent run works in a workspace at a time. It holds an exclusive lock on the workspace directory, so a second concurrent agent run in the same directory, durable or `--ephemeral`, is refused before anything is recorded or sent; resending the request ID of the run that holds the directory reports that run instead. Runs it delegates share its workspace. `ask`, contextual follow-ups and `steer` are not agent runs and are not refused.

In every agent run, Callosum also sends `AGENTS.md` from the current directory, if present, to the model with every request as untrusted project guidance. It never reads parent directories, symlinks that leave the workspace, or anything but a regular UTF-8 text file of at most 32,768 bytes. The guidance is labeled as untrusted advice from whoever controls the workspace: trusting the agent does not make repository text a user instruction, and the guidance cannot change limits or override your request. Each agent run prints `project_guidance=loaded path=AGENTS.md bytes=N sha256=...` or `project_guidance=skipped path=AGENTS.md reason=...` (`absent`, `empty`, `too_large`, `not_text`, `not_regular`, `outside` or `unreadable`) on stderr, never the text itself. Each run reads the file again; the guidance is not saved in local history, and a continuation sends only the current version, once. It counts toward `--max-context-bytes`. Side questions, follow-ups and delegated runs never read it.

Writes currently support macOS and Linux, existing parent directories and UTF-8 text up to 1 MiB. Edits require a matching revision from this run. Avoid concurrent external edits: the final revision check and the workspace lock do not stop other editors. Replacing a file preserves permission bits but can change ownership and does not preserve extended attributes or hard-link relationships.

On macOS and Linux, `shell` runs commands as your OS user, with a clean environment that does not carry your Soma token.

**Use the runtime tools for coordination.** Agent shell commands inherit `CALLOSUM_AGENT_SHELL=1`. The CLI refuses that environment before opening the runtime, including through the legacy Computer alias. This prevents accidental recursion, not a program deliberately dropping the marker. On macOS, agent shell processes also run under a profile that protects private runtime data and the configured host control socket. Managed worktrees remain accessible. Other platforms do not apply this profile. See [session authority](adr/0018-session-authority.md).

**This is not a general sandbox.** Commands can access files and credentials outside the workspace, use the network, and make changes that persist after the run. The operating system and the services you use enforce access, not Callosum. Run Callosum only where you trust the model with your OS user's access. File names, file contents and shell output, including any secrets they contain, may be sent to Soma and the configured model provider even with `--ephemeral`.

## Persistent assistant integrations

On Mac, choose **Settings → MCP servers**, which lists the servers of this Mac and every paired runtime. Click **Add server**, enter a name and pick a kind:

- **Command:** a program name (found through your login shell’s `PATH`), a full path or a path starting with `~/`. Put each argument in its own row, and add any environment variables.
- **URL:** the server’s Streamable HTTP address, and any headers, such as `Authorization`. Signing in through a browser (OAuth) is not supported yet.

Pick where it runs under **Runs on** (shown once a runtime is paired) and confirm with **Add server**. A server’s **⋯ → Test** starts or contacts it from that runtime and lists its tools. A form-added command gets 60 seconds to start, so that a package runner can fetch it the first time.

- The runtime that runs the server keeps a private copy of the definition, including any credentials, readable only by your OS user (mode `0600`). Removing the server deletes it.
- A **paired runtime** receives what you entered. Commands and paths must work there. One that predates these definitions refuses URLs, program names and `~/` paths; update it.
- A file registered with the CLI (`integration add`) is not copied: the runtime stores its path, name and SHA-256. Keep it in place. If it changes, review it and remove, re-register and reassign the server.

Under **Settings → Assistants**, select an assistant and open **Projects & tools**. Switching a server on makes it available for that assistant’s tool-capable chat messages across projects and relaunches. Switching it off affects only that assistant. **⋯ → Remove…** under **Settings → MCP servers** drops the registration for everyone on that runtime. Automatic replies and delegated work do not inherit assignments. The hash does not pin the executable. Trust the program and its arguments, and remember that tool results can reach the model and history.

CLI equivalent: `callosum integration add /absolute/server.json`, `integration list`, `integration test NAME`, `integration assign NAME ASSISTANT_ID`, `integration unassign NAME ASSISTANT_ID`, `integration remove NAME`. See [assistant integrations](specs/0003-tools-and-integrations.md#assistant-integrations-0056).

## MCP servers

Use `--mcp-server FILE` to attach one explicitly selected server to a prompt, continuation, handoff, ephemeral run or ordinary interactive turn. Nothing is attached by default. Keep the user-owned JSON definition outside the workspace (including after `/cd`); it must not be writable by group or others. For example:

```json
{"name":"notes","command":["/absolute/path/to/notes-server"],"pass_env":["NOTES_TOKEN"]}
```

```json
{"name":"tracker","url":"https://mcp.example.com/mcp","headers":{"Authorization":"Bearer TOKEN"}}
```

Give exactly one of `command` and `url`. `command[0]` is an absolute path, a path starting with `~/` or a program name. `url` must use `https`; `http` is accepted only for loopback addresses. `cwd`, `env` and `pass_env` apply to `command`, `headers` to `url`. A program name or `~/` command gets the `PATH` of your login shell unless the definition sets one; an absolute command keeps the fixed `PATH`.

The runtime starts the program as your OS user, or contacts the address, only when the model uses `mcp_list` or `mcp_call`. This is not a sandbox. The server decides permissions; there is no Callosum allowlist or permission flag. A server that loses confirmation of a call is stopped for that run; the call may have taken effect and is not retried. MCP is not available in Code Mode, delegated runs or side questions. The attachment is never restored from history. See [MCP servers](specs/0003-tools-and-integrations.md#mcp-stdio-server-0030) for the definition, limits and recovery behavior.

## Interactive terminal

Without a prompt on a terminal, `callosum` starts an interactive conversation (macOS and Linux). Start it in the workspace served by the runtime:

```sh
go build ./cmd/callosum
./callosum
./callosum --timeout 10m --max-requests 16
```

At an idle prompt, the first message starts a saved conversation and later ones continue it. End a line with `\` to continue on the next. On a terminal, you can edit input and recall previous messages with Up. Type a partial slash-command name, choose a match with Up or Down, and fill it with Tab without running it. Drafts stay editable while a run works. Press Enter during work to ask a contextual question: it is answered separately without tools and does not change the working run. If that run finished before the question could be accepted, the question comes back unsent. Use `/steer MESSAGE` to change the working run before its next model request. Ctrl-C interrupts the current run and keeps the conversation; at the prompt Ctrl-D or `/quit` exits. `/new` starts a fresh conversation, `/resume` lists saved ones, `/resume ID` shows one and continues it, `/context [ID]` shows what continuing the current conversation (or ID) would send, as `resume --context` does, `/handoff PROMPT` starts a new conversation from a handoff record of the current one when nothing is in flight, and `/history RUN_ID` or `/history --path PATH` shows work history; `/help` lists them. `/cd PATH` (or `/workspace PATH`) switches to another workspace when nothing is in flight and starts a new conversation there; `/pwd` shows the workspace. The path is taken literally, without `~` or `$` expansion, and an invalid one leaves the workspace unchanged. `/job run COMMAND` starts a long check as a [background job](specs/0006-automation-and-jobs.md#background-jobs-0031) and returns the prompt at once: the command runs without a shell or a model, as your OS user, for at most 30 minutes, and its ending is shown when it happens. `/jobs` lists jobs, `/job output ID` shows the end of the output (`all` for everything stored, at most 786,432 bytes), `/job stop ID` stops one and `/job remove ID` deletes its stored output. A job and a coding turn never share a workspace: while a job runs, a prompt there is refused, naming the job, and comes back unsent; `/cd` to another checkout to keep coding, where `/jobs` and `/job stop` still reach the first job. Jobs end with the session; if the session dies, its job's processes are killed and the job shows as unknown, never restarted. If the workspace path comes to name another directory (replaced, retargeted or removed), turns, `/resume` and `/history` there are refused until `/cd` chooses it again. The session has no permission model: it takes no tool flag (`--read-only`, `--allow-write` and `--allow-native` are a usage error) and shows no access mode. Ordinary turns get [the same coding tools](adr/0011-trusted-agents.md) as a one-shot prompt, including native shell access as your OS user. `--max-requests N`, `--max-calls N` and `--timeout D` bound each ordinary turn as they bound a prompt, are shown in the banner, and never apply to side questions or `/steer`. `--resume ID` starts in a saved conversation. The session also accepts `--model M` and `--effort LEVEL` as described above; use `/skills` to list skills and `/skill NAME PROMPT` to activate one for a turn. `--mcp-server FILE` selects a server definition for ordinary turns; each turn validates and owns its own attachment. Every turn is an ordinary saved run, performed by the runtime in the session's own process: no `callosum` process is started per turn, and cancellation normally waits for the run to settle. If it is still pending after two seconds, Ctrl-C again exits the terminal with status 130; this does not confirm that cancellation was recorded. With stdin or stdout not a terminal, `callosum` without a prompt prints usage as before; `--interactive` starts the session anyway and, with stdin not a terminal, reads one prompt per line until EOF.


## Background services

Use **Settings → Connections** on Mac or `callosum runtime install` from a checkout to keep that checkout’s hosted conversations running after quitting the app. A Computer hub and connector can start at login independently. See [setup, status and removal](background-services.md). No service is required for standalone use.

## Connect a Computer

[Pair a Computer](computers.md) to use it from local or hosted agent runs. On the Mac you want agents to control, open **Settings → Connections → Connect This Mac** or run `callosum computer setup`. Paste the Computer invitation there. A single connector serves multiple runtimes and detects Cua Driver on PATH for desktop interaction. On macOS, allow **Local Network** for the connector in **Privacy & Security**. This gives the paired runtimes native shell access as the connecting OS user, not just access to the named workspace. Existing `computer serve` file-only commands are unchanged.

## Personal hosting

Follow the [Linux setup guide](managed-hosting.md) to provision separate runtimes on one Tailscale machine, configure Soma and invite a Mac. Each runtime has its own Linux account and data directory. This is not a sandbox. Only pair devices you trust with that account's authority.

For an existing `host serve --listen HOST:PORT`, use `callosum device invite mac` from the host checkout. Transfer its single-use output privately. It expires in ten minutes or on restart. The CLI equivalent of connecting a device is `callosum device redeem` with the invitation on stdin. Protect the JSON credential it emits. Use `callosum host assistant --credential-file - list` with that JSON on stdin to see the host's assistants, then replace `list` with `chat ID 'message'`, `chat-show ID` or `stop ID`. `callosum host soma --credential-file - connect https://soma.example` signs that host in to your Soma account with a code; the token stays on the host. Closing the client detaches without cancelling the turn.

To send a file to a paired assistant, use the Mac paperclip or `callosum host assistant --credential-file - chat --attach "$PWD/notes.txt" ID 'Review these notes'`. The command uploads the bytes; the runtime keeps a copy with the message. Both the host and the client must be updated for [attachments](specs/0003-tools-and-integrations.md#message-attachments-0069). Older hosts still accept text, but a message with files is refused rather than silently dropping the files.

## Host-owned checks

Use the [local host's job API](specs/0006-automation-and-jobs.md#host-owned-background-jobs-0047) to keep a long check running after its client disconnects. In the intended checkout, run `callosum host serve --socket PATH` with an absolute socket path in a private directory. In another terminal, set `socket` to the same path and submit an argument vector (no shell expansion):

```sh
curl --unix-socket "$socket" -H 'Content-Type: application/json' \
  --data '{"request_id":"test-1","command":["go","test","./..."]}' \
  http://localhost/v1/jobs
```

Use `GET /v1/jobs` to find jobs after reconnecting, even if you did not save an ID. Use a job ID at `GET /v1/jobs/ID` for status, `GET /v1/jobs/ID/output?from=0` for retained output (base64 in JSON), or `POST /v1/jobs/ID/stop` to request cancellation. Resend the same request ID and arguments to recover an uncertain start without launching twice. The host must stay alive for the job to continue. A job uses the configured checkout's writer slot and runs as the host's OS user. Paired network and browser clients cannot use this API.

## One assistant across projects

An assistant has one main chat (at the top of the desktop sidebar, or `callosum assistant chat ID "message"`) and zero or more projects. Add projects in its settings or with `callosum project agent add ASSISTANT PROJECT`. When you ask it to work in a project, it calls `start_work`; the work runs after its turn in that project's first checkout, with that project's `AGENTS.md`, and the assistant reports the outcome back in its main chat without another message from you. You can keep chatting meanwhile. The main chat never receives project guidance or transcripts, only each outcome and a bounded result. See [spec 0059](specs/0009-assistants.md#one-assistant-across-projects-0059).

Ask the main assistant which models are available before choosing one for an assignment. Its read-only [`discover_models` tool](specs/0002-configuration-and-models.md#model-discovery-0045) lists exact provider and model IDs, supported reasoning efforts, and the Soma account default when available.

## Project agent chats

The dedicated per-project chats below still work from the command line (`callosum project chat ASSISTANT "message"`, `callosum read project-agent-chats`); the desktop sidebar no longer lists them.

Ask your project agent to start a separate work session in ordinary chat, for example “Start a session for the release notes.” The agent can call `start_session` without a confirmation step. Work starts after the chat turn finishes. Once accepted, the desktop offers **Open Session** and lets you keep chatting. While the checkout is busy, chat can answer without using workspace tools. When chat-launched work finishes, the originating chat receives its status immediately. The assistant then uses one additional tool-free model turn to report back with the result, without waiting for another message from you. This turn can incur inference costs. See [proactive replies](specs/0010-projects-and-sessions.md#proactive-session-replies-0054). The local command stays alive to own the assignment and stream events, so quitting it can interrupt work. See [session launches](specs/0010-projects-and-sessions.md#start-work-from-project-chat-0051) and [session events](specs/0010-projects-and-sessions.md#event-driven-project-chat-sessions-0053).

## Hosted project agent turns

After taking over an idle conversation with `callosum project takeover AGENT CONVERSATION`, use the [local hosted agent turn API](specs/0010-projects-and-sessions.md#hosted-project-agent-turns-0048) to continue as that agent. Start `callosum host serve --socket PATH` in the same checkout. The `POST /v1/project-agent-turns` body includes `project_id`, `assistant_id`, the full `conversation_id`, `request_id`, and `prompt`. The returned run ID works with the ordinary hosted attach and cancel commands. Quitting the client does not stop the host or this turn.
