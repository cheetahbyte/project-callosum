# Commands

## Command line

| Command | Action |
|---|---|
| `axon` | Start an interactive session in the current directory. |
| `axon --callosum` | Use the [experimental Callosum backend](callosum.md). |
| `axon -c` | Continue the most recent session of the current directory. |
| `axon --resume SESSION_ID` | Continue the named session. Replace `SESSION_ID` with its ID. Don't combine with `-c`. |
| `axon --direct` | Run the session in this process without a socket. Other clients can't attach. Don't combine with `--headless`. |
| `axon --separate-host` | Host the session in a separate background process, as `axon --headless` does, and connect the terminal to it. Leaving the terminal then never waits for the session's work or clients. Don't combine with `--direct` or `--headless`. |
| `axon --headless` | [Host a session without a terminal](#axon---headless) on its Unix socket. `axon host` is an alias. |
| `axon ask` | Run one prompt without a terminal interface. |
| `axon search [--limit N] QUERY...` | [Search the web](tools.md#search-the-web) without a model session. |
| `axon fetch [--render] [--offset N] URL...` | [Fetch pages as Markdown](tools.md#fetch-page-content) without a model session. |
| `axon rpc stdio` or `axon rpc` | [Connect a desktop client](#axon-rpc) over standard input and output. |
| `axon attach` | [Connect the terminal interface](#axon-attach) to a session by ID, or to an `axon rpc` process. |
| `axon guest` | Run workspace tools for a host session over standard input and output. See the [RPC design](designs/rpc.md). |
| `axon login SOMA_URL` | [Connect to Soma](configuration.md#providers-and-models). Replace `SOMA_URL` with your Soma server's URL. |
| `axon mcp list` | [List enabled MCP servers](extending.md#list-servers). |
| `axon mcp login SERVER` | [Sign in to an HTTP MCP server](extending.md#sign-in-to-an-http-server). Replace `SERVER` with its configured name. |
| `axon update` | Install the latest commit of the default branch and replace the running binary. Requires Go and repository access. |
| `axon version` | Print the version. |

## Slash commands

Type `/` at the start of a message to list commands, templates, and skills. See [completion keys](interface.md#completion-menu) for when Enter runs a selection and when it only completes it.

By default, `axon` hosts the session in its own process and listens on the session's Unix socket in `~/.axon/run`, so other clients, such as `axon attach SESSION_ID`, can connect. If another process already hosts the session, the terminal connects to it instead. Use `/resume` to switch sessions or `/new` to start another one. `/new`, `/resume`, `/handoff`, and `/restart` wait while the session this process hosts has a run, background commands, or subagents running, so that work stays in view. `/restart` also waits for other clients to leave.

A session this process hosts stops only on a confirmed quit or `SIGTERM`. Leaving it any other way, such as `/detach`, a switch, a closed terminal, or a takeover by another client, releases it: the process keeps serving the session until it has no client and no running work, including background commands and subagents, and then exits. The shell gets the terminal back only then, and Axon prints what it still serves. While it waits, Ctrl+C once says what stopping would end, and Ctrl+C again stops it. Run `axon attach SESSION_ID` to reconnect. To return to the shell at once instead, start Axon with `axon --separate-host`.

| Command | Action |
|---|---|
| `/model` | Pick a model. Type to filter. A resumed session keeps its last model. |
| `/model refresh` | Refresh the model catalog. |
| `/effort` | Pick and remember the thinking level for the current model. |
| `/scoped` | Set the models Ctrl+P cycles through. Press Space to toggle and Enter to save. `/model` still offers every model. |
| `/new` | Start a new session. |
| `/resume` | Pick an earlier session of the session directory. Type to filter by first message. |
| `/cd` | Return to the session directory, or add a path to switch directories. Requires `changeDirectory`. |
| `/compact` | [Compact the conversation](configuration.md#compaction). You can add instructions. |
| `/handoff` | [Start a new session from a handoff](configuration.md#handoff). You can add instructions. |
| `/btw QUESTION` | Ask a side question using a snapshot of the conversation. Replace `QUESTION` with your question. The answer appears in the **Aside** panel, not in the conversation or transcript. Closing the panel discards the answer. |
| `/ro` | Toggle [read-only mode](extending.md#read-only-mode). |
| `/context` | Show estimated [context usage](configuration.md#context-management). |
| `/mcp` | Inspect or manage [MCP servers](extending.md#see-the-servers). |
| `/tasks` | Open the [background task panel](tools.md#background-commands), even if there are no jobs. |
| `/agents` | Inspect or stop [active subagents](extending.md#the-agents-view). |
| `/restart` | Restart Axon and resume the same session with reloaded configuration. In a terminal attached to another process's session, restart only the terminal; that host keeps its configuration. |
| `/detach` | Return to the shell and keep the session. If a run, background commands, or subagents are running in this process, the terminal stays until they finish; run `/detach` again to cancel. If other clients are attached, the process then keeps serving them. Axon prints `Resume with: axon --resume SESSION_ID` once the session ends. In a terminal attached to another process's session, only disconnect. |
| `/quit` | Exit. In a session this process hosts, quitting stops its running work and ends it for other clients, so when either applies, the first `/quit`, Ctrl+D, or double Ctrl+C only says what it would stop, and the next one stops it. Stopped work is recorded as interrupted, and the session stays resumable. In a terminal attached to another process's session, only disconnect. |

### Command menu

The menu matches the first word of the message. It lists built-in commands, [prompt templates](extending.md#prompt-templates), and [skills](extending.md#skills). Typing `/` at the start of a later word offers skills only. The menu doesn't open inside words, code, paths, or URLs.

### Directory completion

With `changeDirectory` enabled, `/cd` expands `~` and resolves relative paths against the working directory. Changes during a run apply from the next model reply. An invalid path leaves the directory unchanged.

[fsearch](tools.md#search-with-fsearch) offers matching directories when the cursor is at the end of a one-line `/cd` command. A bare name searches `cdSearchRoot` (the whole indexed disk by default). A path with a parent searches that parent instead. Relative `cdSearchRoot` values resolve against the session directory.

Select a directory with Tab or Enter, then press Enter again to switch. Without suggestions, type the path yourself. If the menu shows a search error, dismiss it first.

## axon ask

| Flag | Meaning |
|---|---|
| `--json` | Prints one JSON object instead of the reply. See [JSON output](#json-output). |
| `--ro` | Starts or resumes the session in [read-only mode](extending.md#read-only-mode). `--ro=false` turns it off for a resumed session; without the flag, a resumed session keeps its mode. |
| `--resume SESSION` | Continues a saved session. Replace `SESSION` with an ID, a path, or `last`. |
| `--model PROVIDER/MODEL` | Use a particular model. Replace `PROVIDER/MODEL` with an ID from Soma. |
| `--effort LEVEL` | Set the thinking level. Replace `LEVEL` with `off`, `minimal`, `low`, `medium`, `high`, or `xhigh`. |
| `--image PATH` | Attach an image. Replace `PATH` with its path. Repeat the flag for more images. See [Files and images](interface.md#images). |

`axon ask` reads the prompt from standard input when you give none. It prints the reply to standard output.

With `changeDirectory` enabled, the model can call `change_directory`, and `--resume` restores the last saved working directory.

Without `--json`, it also prints the [run summary](tools.md#run-summary) line, `tool: …` lines, and, when the [check](extending.md#checks) gate reached a result other than `none`, a `check: <result>` line to standard error. Standard output stays the reply.

The `ask_user_question` tool returns an error in `axon ask`. Axon waits for every subagent before exiting.

### JSON output

With `--json`, `axon ask` prints one object with these keys:

| Key | Meaning |
|---|---|
| `final_output` | The reply. |
| `session_id` | The id of the session. |
| `usage` | Token usage and cost, including subagents. |
| `tool_calls` | The tool calls of the run. |
| `elapsed_ms` | The wall time of the run in milliseconds. |
| `check` | The last result of the [check gate](extending.md#check-results): `command`, `result`, `steps`, `failedAttempts`, and `openSteps`. |
| `read_only` | `true` when the run ended in [read-only mode](extending.md#read-only-mode). |
| `requests` | Model requests counted by the [run summary](tools.md#run-summary). |
| `read_calls` | How many of the tool calls only read, as counted in the [run summary](tools.md#run-summary). |
| `scripts` | The `codemode` calls of the run. |

### Exit status

| Status | Meaning |
|---|---|
| `0` | The run finished. |
| `1` | The run failed. |
| `2` | The arguments are invalid. |
| `3` | The run finished, but the check gate ran out of attempts. The reply is still printed. |
| `130` | The run was interrupted. |

## axon rpc

Start `axon rpc stdio` (or `axon rpc`) as a child process in the project directory. Use pipes, not a terminal. Keep one process open per session. It accepts `--resume`, `--model`, `--effort`, and `--ro` as with `axon ask`. It receives prompts over standard input, not as command-line arguments.

1. Send one JSON object per line. Start with a handshake and wait for its reply:

   ```jsonl
   {"id":1,"method":"hello","params":{"version":1}}
   ```

2. Send a prompt with a new request ID:

   ```jsonl
   {"id":2,"method":"prompt","params":{"text":"Summarize this repository."}}
   ```

3. Match replies to requests by `id`. Check for `error` before using `result`. Notifications have a `type` and can arrive before a reply. For each `event` with `source: "root"`, `kind: "delta"`, and `data.kind: "text"`, append `data.text` to the current reply. Don't append the complete `assistant` message a second time.
4. Use the returned `operation_id` to steer, queue a follow-up, or abort. Handle `question` notifications so the agent doesn't wait indefinitely. Wait for `operation_finished` for the outcome, then send another prompt or shut down:

   ```jsonl
   {"id":3,"method":"shutdown","params":{}}
   ```

To test the app without a model account, use the [scripted model handshake](designs/rpc.md#test-a-client-with-a-scripted-model) instead of the first request.

Read standard output and standard error concurrently. Standard output carries protocol messages; standard error carries diagnostics. An acknowledgment means accepted, not saved. To retry safely, send the same `key` with each attempt. A `committed` or `delivered` event confirms persistence.

Send `shutdown` to cancel active work and exit. Closing standard input also cancels active work. Keep reading output until the process exits.

Use only trusted clients. Read-only mode is not a sandbox. See the [RPC protocol](designs/rpc.md) for retry and recovery rules, history, offline client tests, isolated credentials, and host and guest sessions.

`axon --headless --stdio` is the same as `axon rpc stdio`.

## axon --headless

```sh
axon --headless [-c | --resume SESSION_ID] [--model PROVIDER/MODEL] [--effort LEVEL] [--ro] [--grace DURATION]
```

Hosts a session on its Unix socket in `~/.axon/run` without a terminal. When clients can connect, it prints the host metadata as one JSON line to standard output. It keeps running on `SIGHUP`, so it outlives the terminal that started it. It exits on `SIGTERM` or `SIGINT`, or after `--grace` (default `30s`) with no client and no running work: no run, background command, or subagent. Background commands of the session end when the host exits.

With `--stdio`, it speaks RPC over standard input and output, like [`axon rpc stdio`](#axon-rpc), and rejects `--grace`. `--model`, `--effort`, `--ro`, `--grace`, and `--stdio` require `--headless`. `axon host` accepts the same flags except `--stdio`, and `axon host list` prints the live hosts.

## axon attach

Run `axon attach SESSION_ID` to connect the terminal to a session. It behaves like `axon --resume SESSION_ID`: it connects to the process that hosts the session, or hosts the session itself.

Run this from a terminal to launch and connect to an RPC process over Secure Shell (SSH). Replace `HOST` with a host where `axon` is installed and configured:

```sh
axon attach -- ssh HOST axon rpc --resume last
```

Use `--label NAME` before `--` to set the remote badge. Replace `NAME` with your preferred label. Ctrl+E detaches the interface; `axon attach` shuts down its RPC connection on exit. See [queue behavior in `axon attach`](interface.md#queued-messages-and-steering) for image support.

## Switching from Pi

Configure providers in Soma. You can reuse compatible [hooks, skills, prompt templates, subagents, and MCP configuration](extending.md).
