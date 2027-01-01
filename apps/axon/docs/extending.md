# Extend Axon

Configure [MCP and codemode](#mcp), [hooks](#hooks), [skills and prompt templates](#skills-and-prompt-templates), [subagents](#subagents), [checks](#checks), or [scope controls](#scope-controls).

## MCP

Axon exposes [Model Context Protocol](https://modelcontextprotocol.io) (MCP) tools to the model through [codemode](#codemode), not as individual tool declarations.

### MCP configuration

Axon reads `~/.agents/mcp.json` and `mcp.json` in the config directory (`$AXON_HOME`, or `~/.axon`). Both use the format that Pi and other clients share. A Pi file works unchanged. Its `exposure` and `toolExposure` keys are read, but every value other than `hidden` means codemode. See [Exposure](#exposure).

Servers are merged by name. An entry in the config directory replaces the entire shared entry with the same name. This includes `"enabled": false`, which disables a shared server.

```json
{
  "mcpServers": {
    "files": { "command": "npx", "args": ["-y", "@modelcontextprotocol/server-filesystem", "."], "env": { "TOKEN": "${FILES_TOKEN}" } },
    "docs": { "url": "https://example.com/mcp", "headers": { "Authorization": "Bearer ${DOCS_TOKEN}" }, "exposure": "deferred" },
    "tracker": { "url": "https://example.com/tracker", "exposure": "codemode", "toolExposure": { "delete_*": "hidden", "search": "direct" } },
    "old": { "url": "https://example.com/old/mcp", "enabled": false }
  }
}
```

| Key | Meaning |
|---|---|
| `command`, `args`, `env` | Start a stdio server. |
| `url`, `headers` | Connect to a Streamable HTTP server. |
| `transport` | `stdio`, `http`, or `streamable-http`. The legacy SSE transport is not supported. |
| `enabled` | `false` skips the server. |
| `exposure` | `hidden` hides the server's tools. See [Exposure](#exposure). |
| `toolExposure` | Exposure per tool. See [Exposure](#exposure). |

`${NAME}` in `env` and in header values is replaced by the environment variable, or by nothing when it is unset.

Axon never reads a project's own `mcp.json`, for the same reason as hooks. Missing files are ignored. An unreadable or malformed file produces a warning without discarding servers from the other file. An invalid entry is skipped with a warning; it does not restore a shared entry that it replaced.

### Exposure

`exposure` says whether the model reaches a server's tools:

| Value | Meaning |
|---|---|
| `codemode` (default) | The model reaches the tools from [scripts](#codemode). The system prompt names the servers. |
| `hidden` | The tools are unreachable for the model and for scripts. |

`direct`, `deferred`, and `codemode-deferred`, which other clients use, are read as `codemode` without a warning, so a shared file keeps working. An unknown value shows a warning and counts as `codemode`.

`toolExposure` maps a tool's original name, or a pattern with `*` (matching any run of characters), to a value. The first of these wins:

1. An exact name.
2. The first matching pattern in file order.
3. The server's `exposure`.

A subagent reaches MCP tools only when its definition lists `codemode`. See [Subagents](#tools).

### Tool names

An MCP tool is `mcp__<server>__<tool>` everywhere: in scripts and in hooks. Every character other than an ASCII letter, digit, or `_` is replaced by `_`.

When two tools of a server end up with one name, each gets a suffix of `_` and six hex digits derived from its original name, so none hides another. A name longer than 64 characters is cut and gets the same suffix, because model providers limit tool names to 64 characters.

### Connections

An interactive session connects every enabled server in the background once the first prompt is drawn. Nothing waits for it: you can type and send at once, and a script that uses a server before it is ready waits for that server alone. The `mcp` status line segment follows each server as it connects. A server that fails, for example one that needs login, gets one warning in the transcript when all servers are done. `/mcp` shows the reason and can log in or connect again.

- `/new`, `/resume`, and `/handoff` connect the servers of the new session the same way.
- `axon ask` connects a server only when a script first uses it.
- A stdio server starts in the session directory. Switching directories does not move servers. `axon` stops them, with their process groups, when the session ends.
- `axon` ends an HTTP session with a DELETE request.
- Subagents share the session's connections and tool lists.
- Connecting and listing wait 60 seconds. A call waits 5 minutes.

Each connection refreshes a cached copy of the server's tool list in `<config>/cache/mcp/<server>.json`. Scripts see the cached tools in `ALL_TOOLS` before the server connects.

### MCP hooks

`PreToolUse` and `PostToolUse` see an MCP tool as `mcp__<server>__<tool>` with the tool's own arguments, so a matcher such as `mcp__tracker__.*` works. The call is a nested call of the script, and its `parent_tool_use_id` is the `codemode` call's id. See [Hooks](#hooks).

### See the servers

#### In a session

`/mcp` opens a menu above the input box with one row per server from the live session. Opening it does not connect anything. The top edge counts the connected servers, and each row shows the following:

- A dot: green when connected, yellow when the server needs login, red after an error, and hollow when it is off.
- Its name.
- Its target: the host and path of the URL, or the command name.
- Its state: the number of tools, `needs login`, `not logged in`, `not connected yet`, the reason of the last failed connection, `disabled in mcp.json`, or `off for this session`.

Use ↑ and ↓ to select a server. These keys act on it:

| Key | Action |
|---|---|
| `r` | Closes the server's connection and connects again. |
| `l` | Logs in to an HTTP server that uses OAuth, as `axon mcp login` does, in your browser, then connects it. |
| `d` | Turns the server off for this session, or on again. Scripts do not reach a server that is off. `mcp.json` is not changed. |
| Esc | Closes the menu. |

A failed action leaves a warning in the transcript. While the menu is open, the row below the input box lists the keys that apply to the selected server.

The `mcp` status line segment shows `connected/enabled`.

#### List servers

`axon mcp list` lists the enabled servers in `mcp.json`. Each line has these fields, separated by tabs:

1. The server's name.
2. The transport.
3. The credential state: `credentials stored`, `no stored credentials`, `authorization header`, or `-` for a stdio server.
4. The server's exposure.

### Sign in to an HTTP server

When an HTTP server answers 401, the tool tells the model to ask you to run:

```sh
axon mcp login docs
```

The command follows the MCP authorization specification:

1. It finds the authorization server through the server's protected resource metadata.
2. It registers a client dynamically.
3. It opens your browser with PKCE (`S256`) and the `resource` parameter.
4. It waits for the redirect on `127.0.0.1`.

The tokens go to `mcp-auth.json`, readable only by you. `axon` refreshes an expired access token before a request, and once after a 401.

A server with an `Authorization` header in `mcp.json` does not use OAuth.

Sign-in requires dynamic client registration and Proof Key for Code Exchange (PKCE). Axon doesn't resume a dropped response stream or open a separate stream for server-initiated messages.

## Codemode

`codemode` runs a [Starlark](https://github.com/google/starlark-go/blob/master/doc/spec.md) script that calls tools. Intermediate results stay out of the conversation unless the script outputs them. Scripts have no direct access to files, the network, the environment, or a clock.

```python
result = tools.bash({"command": "head -n 20 README.md"})
if hasattr(result, "error"):
    fail(result.error)
text(result)
```

### When codemode is offered

The `codemode` setting in `settings.json` decides:

| Value | Effect |
|---|---|
| `true` | Always offer the tool. |
| `false` | Never offer it. MCP tools are then unreachable, and a startup warning names the servers. |
| absent | Offer it when an enabled MCP server may have `codemode` tools: its `exposure` is `codemode` or absent, or one of its `toolExposure` values is `codemode`. |

`axon` decides this from `mcp.json` and `settings.json` alone, without contacting a server. The tool works in `axon ask` too.

### Scripts

For regexes and shell commands, prefer raw strings such as `r"remote\."`. Axon preserves unknown backslash escapes such as `\.` in ordinary strings, but Starlark still interprets valid escapes such as `\n` and `\b`.

A script is an ordinary Starlark file, not the body of a function. Nothing is output implicitly, and there is no top-level `return`.

`while` loops, recursion, `if` and `for` at the top level, and assigning a global name again all work. Starlark has no `import`, classes, `try` and `except`, `raise`, `async`, or `global` statements. A script that uses one of them fails with a hint about what to use instead.

### Globals

| Global | What it does |
|---|---|
| `tools.<name>({...})` | Calls a tool with one dict and returns its result. `getattr(tools, name)` takes the name from a variable. |
| `parallel([{"tool": name, "args": {...}}, ...])` | Runs calls at once and returns their results in order. |
| `text(value)`, `image(value)` | Add output. `text` keeps a string as it is and adds any other value as JSON. |
| `print(...)` | Adds a line after the output. |
| `exit()` | Ends the script and keeps its output and stored values. |
| `fail(message)` | Ends the script as failed. |
| `store(key, value)`, `load_value(key)` | Keep JSON values for later scripts of the session. `load_value` returns `None` for a missing key. |
| `json.encode`, `json.decode` | Convert between values and JSON text. `json.dumps` and `json.loads` are the same functions. |
| `ALL_TOOLS`, `search_tools(query, limit=10, namespace=None)`, `describe_tool(name)`, `describe_namespace(name)` | Find tools. |

`load` is a Starlark keyword, so the function that reads stored values is `load_value`.

### Tools a script can call

A script can call `image`, `grep`, `find`, `multi_grep`, `bash`, `edit`, `fetch_content`, and `web_search` when available, plus MCP tools whose exposure is not `hidden`. The legacy `read`, `write`, and `ls` calls require a toolset explicitly providing them.

It cannot call `codemode`, `ask_user_question`, `context_recall`, the subagent tools, or `task_stop`.

A tool's result is its text:

- Text with images is a dict with `text` and `images`. For a single local image, use `image(tools.image({"path": "photo.png"}))`.
- One image alone is an image value for `image()`.
- An MCP tool with an output schema gives its structured content as dicts and lists.

### Failed calls

A failed call doesn't stop the script. It returns an error value with one attribute, `error`, the reason. A tool error, a hook that blocks the call, an unknown tool, invalid arguments, and a tool's own timeout all give an error value:

```python
r = tools.bash({"command": "make test"})
if hasattr(r, "error"):
    fail(r.error)
```

- A successful result never has the `error` attribute, also when it is a dict with an `"error"` key.
- `text(r)` and `store(key, r)` write an error value as `{"error": "..."}`. `load_value` returns that as an ordinary dict.
- When calls failed, the console output ends with a warning that says how many.
- A stop with Esc or Ctrl+C and the script's time limit stop the script; they never become error values.

### Finding tools

`ALL_TOOLS` lists only the tools known so far: the built-in tools and the MCP tools already listed in the session or in the cache.

`search_tools` finds the rest and connects the servers it needs, for at most 10 seconds each. It returns a list of dicts with `name`, `namespace`, and `description`. A server that does not answer is named in a `warning:` line of the console output.

`describe_tool(name)` returns a dict with `name`, `description`, `input_schema`, and `output_schema`. The schemas are the tool's JSON Schemas; `output_schema` is `None` when the tool has none. `describe_namespace(name)` lists one MCP server's tools, one line each.

`tools.mcp__<server>__<tool>` works without a search first.

### Parallel calls

`parallel` checks every descriptor before any call runs: each one is a dict with exactly the keys `tool`, a name, and `args`, a dict. A malformed list fails the script, and none of its calls run.

At most 16 calls of a batch run at once, from their `PreToolUse` hook to their `PostToolUse` hook. A failed call gives an error value at its place, and the other calls keep running. Writes to one file never overlap and run in list order, also when hooks change the file a call writes.

Calls outside `parallel` run one at a time, in the order the script makes them.

### Script limits

An optional first line sets the output and time limits:

```python
# @options: {"max_output_tokens": N, "timeout_ms": N}
```

| Option | Meaning |
|---|---|
| `max_output_tokens` | The output limit, 100 to 100,000 tokens. Default 10,000. Longer output keeps its start and end, and the full text goes to a file in the session's `.blobs` directory. |
| `timeout_ms` | The time limit, at least 100 ms. None by default. |

- A script runs at most 10,000,000 execution steps. A step counts interpreter work, not time or memory.
- A stored value can have up to 256,000 characters, and all stored values up to 1,000,000. A character is a Unicode code point of the JSON as the session file saves it, where `<`, `>`, and `&` take six characters each. A `store` above a limit fails the script. When the stored values already exceed the total, for example from an older version, a `store` that makes the total smaller is allowed, and the script must end within the limit.
- Stored values survive `axon -c`, `--resume`, and compaction. A script that fails or stops stores nothing.
- Output can have up to 16 MiB and 100,000 items.

There is no memory limit for a script. A script that builds very large values can use up the memory of the `axon` process and end it.

A script that fails, runs out of steps, or times out returns a normal result that starts `Script failed`, with the error and its line number. The output so far is kept.

Only an abort is an error result. Esc or Ctrl+C stops the script, also when it loops without calling a tool, and kills the commands it started. The call returns `Operation aborted`. A built-in function that is busy, such as one `json.encode` of a large value, finishes before the script stops.

### Script hooks

`PreToolUse` and `PostToolUse` run for the script and its nested calls. Nested calls include `parent_tool_use_id`. A hook that blocks a nested call gives the script an error value. See [codemode transcript rows](tools.md#codemode-calls).

## Hooks

Hooks run commands in response to session events. Axon reads `hooks.json` only from the config directory, not from projects. The file uses Claude Code's format. You can copy or link a compatible Pi file there.

An unreadable or malformed file disables hooks and produces a warning. Set `disableAllHooks` to `true` to disable hooks explicitly.

### Events

| Event | Notes |
|---|---|
| `SessionStart` | Sources: `startup`, `resume`, `clear`, `compact`. |
| `UserPromptSubmit` | |
| `PreToolUse` | |
| `PostToolUse` | |
| `PostToolUseFailure` | |
| `Stop` | |
| `PreCompact` | Matchers: `manual`, `auto`. |
| `SessionEnd` | Reasons: `prompt_input_exit`, `clear`, `resume`, `other`. |

`axon` ignores other events in the file.

### Handlers

- A handler has `"type": "command"`, as a shell `command` or as `command` with `args`. Other types are not supported.
- `${CLAUDE_PROJECT_DIR}` names the session directory, not the changed working directory. The hook environment uses the same value.
- An `if` rule such as `Bash(git *)` narrows a handler.

### Matchers

- An empty matcher, `*`, or an absent matcher matches everything.
- A matcher made of letters, digits, `_`, `-`, spaces, `,`, and `|` is an exact list of names.
- Anything else is an unanchored regular expression.
- Tool matchers are tested against both Claude Code's tool name and the name in `axon`.

### Tool names

| `axon` tool | Hook name |
|---|---|
| `bash` | `Bash` |
| `task_stop` | `TaskStop` |
| `read` | `Read` |
| `write` | `Write` |
| `edit` | `Edit` |
| `grep` | `Grep` |
| `find` | `Glob` |
| `fetch_content` | `WebFetch` |
| `web_search` | `WebSearch` |
| `ask_user_question` | `AskUserQuestion` |
| `codemode` | `codemode` |
| MCP tools | `mcp__<server>__<tool>` |

Calls that a script makes are named like calls by the model.

`tool_input` keeps the `axon` fields and adds Claude Code's, such as `file_path`.

### Input

A hook receives one JSON object on standard input with `session_id`, `transcript_path`, `cwd`, `hook_event_name`, and the event's own fields.

For tool events, `cwd`, the hook process directory, path matchers, and rewritten paths use the calling reply's directory snapshot. This also applies to nested calls and subagent calls. `UserPromptSubmit` uses the working directory when the run starts; `Stop` and automatic compaction hooks use the reply's snapshot. Session start, session end, and manual compaction hooks use the working directory when invoked.

The tool events of a call that a script made also carry `parent_tool_use_id`, the id of the `codemode` call. The nested call's own `tool_use_id` is that id, a dot, and a counter from 1.

### Output

Exit code 2 blocks. The standard error is the reason.

Standard output that starts with `{` and ends with `}` is read as JSON:

- `hookSpecificOutput` with `permissionDecision`, `permissionDecisionReason`, `additionalContext`, and `updatedInput`.
  - `deny` blocks.
  - `ask` also blocks, with the reason `Not approved: …`, because there are no permission prompts.
- `decision: "block"` and `reason`.
- `continue: false` and `stopReason`.
- `systemMessage`.

Plain standard output counts as context only for `SessionStart` and `UserPromptSubmit`. `axon` cuts context at 10,000 characters.

### Timeouts

The default timeout is 600 seconds, except 30 for `UserPromptSubmit` and 1.5 for `SessionEnd`. A handler's own `timeout` (in seconds) wins.

A hook that runs too long is killed with its process group and counts as having returned nothing.

### Hook execution

- The hooks of one event run in parallel, and identical commands run once.
- `UserPromptSubmit` runs for a prompt that starts a run. It does not run for a steering message or follow-up you queue while a reply is running.
- Interactive mode runs `SessionStart` after the first prompt is drawn, so the interface stays usable. Esc cancels the hooks. `SessionEnd` hook output at exit is not shown.

## Skills and prompt templates

### Skills

A skill is a directory with a `SKILL.md` file. The frontmatter of the file has `name` and `description`.

To shorten the model's skills index, add an optional top-level `prompt-description` to the frontmatter. Include the conditions that trigger the skill and any exclusions. The command menu keeps `description`. If `prompt-description` is missing or blank, the index uses `description` too.

```yaml
---
name: review-tests
description: Review an existing test suite for missing assertions and false positives.
prompt-description: Audit existing tests, not new test writing.
---
```

Set `disable-model-invocation: true` to omit a skill from the index but keep `/skill:NAME` available.

`axon` reads skills from:

- `<config>/skills`
- `~/.agents/skills`
- `.agents/skills` in the working directory and each parent

Type `/skill:NAME` in a message. Replace `NAME` with the skill name. The command menu lists skills. See [Commands](commands.md#command-menu).

### Prompt templates

A prompt template is a `.md` file named after the command. `axon` reads templates from `<config>/prompts`.

Type `/NAME` to run a template. Replace `NAME` with its filename without `.md`. You can add arguments. Templates support `$1` to `$9`, `$@`, and `$ARGUMENTS`.

Axon includes `/super` as a fallback template for coordinating leads and workers on a task. For example, `/super implement a parser` passes `implement a parser` to the template. The template asks the root agent to start leads with `can_delegate: true`. Leads can then start workers. Set `defaultLeadModel` and `defaultWorkerModel` in `settings.json` to choose their models. To replace it, create `super.md` in `<config>/prompts` or a directory listed in `paths.prompts`. A user template named `super.md` always takes precedence over the built-in template.

### Reuse existing folders

To use folders without copying them, list them in `settings.json`:

```json
{
  "paths": {
    "skills": ["~/.pi/agent/skills"],
    "prompts": ["~/.pi/agent/prompts"]
  }
}
```

`paths.agents` works the same way for [subagent definitions](#definitions).

## Subagents

The `Agent` tool starts a subagent: a second model conversation with its own tools and session file, run inside the same process. The model decides when to use it. You can also ask for one.

### Turn subagents off

To make the model do all work itself, set `subagents` to `false` in `settings.json`:

```json
{ "subagents": false }
```

The model then gets none of the subagent tools, no agent definitions are loaded, `@agent-<name>` mentions do nothing, and the agent picker is empty. The setting is read when a session starts. A resumed session keeps its earlier subagent calls in its history, but can't start or resume a subagent.

### Definitions

`axon` reads definitions, one Markdown file each, from `<config>/agents/*.md` and then from the directories in `paths.agents` in `settings.json`. A later definition replaces an earlier one with the same name, ignoring case.

To reuse the folder you have for Pi, list it:

```json
{ "paths": { "agents": ["~/.pi/agent/agents"] } }
```

Or link it:

```sh
ln -s ~/.pi/agent/agents ~/.axon/agents
```

A definition has frontmatter and a body. The name comes from `name`, or from the file name. Every key is optional.

| Key | Meaning |
|---|---|
| `name` | The type the model passes as `subagent_type`. A name with `:` is skipped with a warning. |
| `display_name` | The name shown in output. Defaults to `name`. |
| `description` | Shown to the model when it picks a type. Defaults to the name. |
| `model` | `provider/model`. Without it, the subagent uses the parent's model. See [Model fallback](#model-fallback). |
| `thinking` | A thinking level. Defaults to the parent's. |
| `max_turns` | Turn limit. Without it there is none. |
| `tools` | The tools of the subagent. See [Tools](#tools). |
| `skills` | Absent or `true`: the subagent gets the skills index. `false` or `none`: no skills. A list: those skills are loaded into its prompt. A name that is not among your skills shows a warning at startup. |
| `prompt_mode` | `append` adds the body to your system prompt. Anything else replaces the system prompt with a short one plus the body. |
| `enabled` | `false` hides the definition from the model. |

`general-purpose` is built in: every tool, your system prompt, and no body. A file named `general-purpose.md` replaces it. An unknown `subagent_type` falls back to `general-purpose`.

#### Allow a subagent to delegate

The root agent grants delegation when it starts a subagent:

```json
{
  "prompt": "Split the task into bounded worker assignments, review the results, and report the combined outcome.",
  "description": "Coordinate bounded worker tasks",
  "subagent_type": "general-purpose",
  "can_delegate": true
}
```

`can_delegate` is a boolean and defaults to `false`. No configuration or special agent definition is needed.
Only the root agent can grant it. Workers cannot spawn subagents or grant delegation to another worker.
Workers always run in the foreground; omit `run_in_background` or set it to `false`. Background requests are rejected.

Resume preserves the original capability, including after restarting axon. The `can_delegate` argument is ignored on root resume calls.
A resume cannot elevate a non-delegating subagent. Older session files without the capability remain non-delegating.

#### Model selection when delegating

In an `Agent` call, use a family name to follow the latest version in the available catalog. For example, with `chatgpt/gpt-6.2-sol` and `chatgpt/gpt-6.10-sol`, `model: "sol"` selects `chatgpt/gpt-6.10-sol`. Axon recognizes both `series-version-family` and `series-family-version` (for example, `opus` in `claude-opus-5-5`). Version components can be separated by dots or hyphens. Exact IDs take priority. If providers or series differ, or the latest version is tied, use the full `provider/model` to pick one.

#### Model fallback

A subagent uses the parent's model, with a warning at startup, when:

- the provider is not defined, or
- the provider has a model list (its `models` in `models.json`, or a cached list) that does not contain the model.

A provider without any list takes the model by id.

#### Tools

`tools` is a comma-separated list or a block list of tool names. It also accepts `*` or `all` for every tool a subagent can have, and `none`.

- **Default:** without `tools`, a subagent has `bash`, `edit`, `grep`, `find`, and `image`. The legacy `read`, `write`, and `ls` tools must be named explicitly; `*` does not include them.
- **Aliases:** `glob`, `multiedit`, `webfetch`, and `websearch` are read as `find`, `edit`, `fetch_content`, and `web_search`.
- **Unknown names:** a name that is not a tool a subagent can have shows a warning at startup and is skipped.
- **`codemode`:** a subagent can have it, but not by default. It has it only when its definition lists it or uses `*`. Its scripts can call only the tools of the subagent's own list.
- **MCP tools:** a subagent reaches them only from scripts, so its definition has to list `codemode`. `mcp` is no longer a tool name and is skipped with a warning.

### How subagents run

- **Background is the default.** `Agent` returns an id at once. When the subagent ends, its result arrives in your conversation as a `<task-notification>`, and if you are idle it starts a turn. Pass `run_in_background: false` to block until the result.
- **Limits.** Direct subagents and their workers share eight running slots. More wait in order. Delegation requires `can_delegate: true` on the original root `Agent` call and stops after one extra worker level. Workers run only in the foreground and cannot spawn subagents. Subagents cannot run background commands, ask you questions, or change their working directory.
- **Turn limit.** `max_turns` is per call or per definition, and there is no default. It counts the replies of one run. The subagent pauses once its last allowed reply and that reply's tool results are complete; it isn't asked to wrap up. Its status is `paused`, and the agents view and the result show "Paused (turn limit)". The result, and a background subagent's notification, hold the subagent's last text, the files its `edit` and `write` calls changed (also inside `codemode`) with the lines those calls added and removed (an edit counts its old and new texts, a write the previous and new content, also outside git), a note that changes made through `bash` aren't listed, the number of queued steering messages that were dropped, and a complete call that continues it, such as `Agent({"resume":"<id>","prompt":"Continue where you left off.","description":"<description>","subagent_type":"<type>","max_turns":<limit>})`. Repeat dropped steering messages in the resume prompt.
- **Questions.** A background subagent can call `ask_parent`. The question reaches the model, which answers with `answer_subagent_question`. A foreground subagent cannot ask, because its parent is waiting. A question the parent leaves unanswered when it ends its turn is declined, and the subagent continues on its own judgment.
- **Mentions.** Type `@agent-<name>` in a message to ask for a subagent. The `@` menu lists the enabled subagents above the files. When you send the message, a note after it tells the model to call `Agent` with that `subagent_type`; the model still writes the task. Mentions of enabled subagents show in the accent color.
- **Management.** `get_subagent_result` reads a result, with `wait: true` to wait for it. A waiting call returns early if the subagent asks a question. Each waiter stays attached to the run it joined, even if that subagent is resumed before the waiter receives its result. `steer_subagent` sends a message to a running subagent. `Agent` with `resume` set to an id continues a finished or paused subagent of the same session with a fresh `max_turns` budget, also after you resumed that session in a new process.
- **Directory.** A child takes the directory of the reply that starts it for tools, its environment block, log header, and tool hooks. Running children keep it; resumed children use their own log's directory. Appending definitions also get that directory's instruction files missing from the parent's system prompt. Non-appending definitions get no project instructions.
- **Sessions.** Each subagent has its own session file next to yours. `-c` and `/resume` skip them, and `axon --resume <id>` opens one.
- **Read-only mode.** A run takes the session's [read-only mode](#read-only-mode) when it starts, at spawn and at resume, and keeps it until it ends. A later change of the mode doesn't reach a running subagent.
- **File-scope fence.** An `Agent` prompt that names one plan under `docs/plans/` and one task sets the subagent's [fence](#file-scope-fence) from that task's Files line, and an edit outside it gets a reminder to record a deviation. A resumed subagent takes its fence from its first user message. The session's own fence doesn't reach it.
- **Hooks.** `PreToolUse` and `PostToolUse` run for a subagent's tool calls, with `agent_id` and `agent_type` added. `UserPromptSubmit` and `Stop` do not.
- **Cost.** The `cost` segment and the `usage` of `axon ask --json` include what subagents cost. A subagent's usage is recorded in your session when its run ends, so the total stays right after a resume.
- **Ending.** Cancelling a subagent cancels its entire subtree, including queued workers. `axon ask` waits for every subagent before it exits. Ending an interactive session stops them, and so do `/new` and `/resume` for the session they leave, without blocking the screen. A subagent whose tool does not stop is waited for at most 5 seconds.

The `subagents` status line segment shows `1 subagent` or `N subagents` while any run, from the moment one starts.

### The agents view

`/agents` opens a management panel with only working agents and agents waiting for input. Waiting agents come first, then working agents, oldest first. Each row shows:

- A state icon: `✽` for working or a yellow `✻` for waiting for input.
- The agent's name and model.
- Its current activity: the latest tool call, `Thinking…`, or its question.
- Its elapsed time.

Finished, failed, stopped, and paused agents do not appear. The panel does not show transcripts or result previews. Its title counts the running agents.

| Key | Action |
|---|---|
| ↑, ↓ | Select an agent. |
| Ctrl+X | Stops the selected agent and its entire subtree. |
| Esc or Ctrl+C | Closes the panel. |

The panel updates when an agent starts, calls a tool, asks, or ends. While agents work, their elapsed times and icons also update.

See the [subagent tree](interface.md#subagent-tree) for the display during a run.

## Checks

Before the main session's work may end, `axon` runs the project's check command when the work changed files. A failing check goes back to the model, which keeps working until the check passes or the attempts run out.

### Name the check

Add a line that starts with `Check:` to an instruction file, with the command as the line's first code span:

```markdown
**Check:** `./scripts/check.sh` must pass before a commit.
```

List markers (`-`, `*`, `+`, `1.`) are ignored, and so is bold around the label: `**Check:**`, `**Check**:`, `__Check:__`, and `__Check__:` count like a plain `Check:`. Lines inside fenced code blocks don't count, and a `Check:` line without a code span names nothing.

Of the instruction files that apply to the working directory, the one closest to it with such a line wins. The global `AGENTS.md` in the config directory can name a check too; a project file with a `Check:` line wins over it. The command is read again each time the gate fires, from the current working directory, so after `/cd` the other project's check applies.

Without a `Check:` line, the check is skipped; the [plan step gate](#plan-steps) still applies.

### Approve a project check

A check from the global `AGENTS.md` runs without approval. A check from a project's instruction file runs only when `state.json` in the config directory approves it: the key `checks` maps the instruction file's real path (symbolic links resolved) to the exact command text.

```json
{ "checks": { "/home/ada/project/AGENTS.md": "./scripts/check.sh" } }
```

If the command text changes, the approval no longer applies.

In an interactive session, a check that isn't approved yet asks first, in the same panel `ask_user_question` uses. The question names the repository, the command, and the instruction file, and offers three choices:

| Choice | Effect |
|---|---|
| Run and remember | Runs the check and stores the approval in `state.json`, so this command from this file runs without asking from then on. |
| Run once | Runs the check, also for the retries of the same pending work, and asks again for later work. |
| Don't run | Skips the check for the rest of the session and shows a notice. The result is `declined`. The plan step gate still applies. |

Dismissing the panel with Esc, or typing an answer of your own, skips the check for this gate only (`declined`); the next gate asks again.

In `axon ask`, a check that isn't approved is skipped and reported as `not-approved`.

### When the check runs

The gate tracks pending work. When a run starts and no work is pending, `axon` takes a baseline of the working tree and of the plan checkboxes. Later runs, such as the ones that deliver a subagent's result, keep that baseline until the gate reaches a result.

The gate fires when a run of the main session is about to end: the model replied without tool calls, nothing is queued, and the [Stop hooks](#hooks) didn't continue the run. It also fires after the Stop hooks used their 8 continuations. It doesn't fire when a hook stopped the run; the work stays pending.

The check runs only when the work changed something since the baseline:

- In a git repository, a change is a new commit at `HEAD`, a different `git diff HEAD`, or a new, changed, or removed untracked file that isn't ignored. A commit made during the work counts, so does an edit to a file that was already modified.
- Outside a repository, a change is a successful `edit` or `write` call, including calls inside `codemode`, of the main session or its subagents.
- A changed box in a plan file (see [Plan steps](#plan-steps)) counts as a change too.

A run that changed nothing runs no check and reports `unchanged`.

### Waiting for subagents

Subagents never run the gate; the main session's gate covers their combined change. While a subagent of the session is running, neither the plan step gate nor the check runs, because the agents share one working tree. A notice says that the check waits for N agents, and the work stays pending with its baseline from before the subagents' edits.

When the last subagent finishes, its notification starts a run of the main session as usual, and the end of that run fires the gate. When no notification starts a run, the gate fires on its own; a failure starts a run with the failure injected.

### Plan steps

The baseline includes the checkboxes of every Markdown file under `docs/plans/` at the repository's top level. When the gate fires, each `### Task` section in which a box was ticked or unticked since the baseline must have every step ticked (`- [x]`) or marked `Blocked:` with a reason:

```markdown
- [ ] Verify on the device. Blocked: no device available.
```

A `Blocked:` with nothing after it leaves the step open.

Sections without a changed box aren't checked, and steps added during the work belong to their section. Rewording an open step, or writing a new plan with only open boxes, isn't a changed box.

Open steps are sent to the model as an injected message with source `check` that lists them per plan and section and asks to finish them or mark them `Blocked:`. The plan step gate needs no `Check:` line and no approval, and it runs before the check: the check runs only once no step is open.

### Check execution

The check uses the current working directory and the same shell, environment, prefix, and output limits as `bash`. Axon logs each result in the session and shows it in the transcript. Failed checks inject the command, exit code, and output into the conversation. Esc cancels the check and ends the run.

### Run record

When changed work ends, the gate also writes a **run record**. It examines newly ticked `Run` and `Capture` steps in the plan sections the gate checks. Before the configured check runs, it can send one advisory listing steps without evidence; the message does not count as an attempt or block completion. The transcript shows the record in addition to the check rows. `axon ask --json` includes it as `record` (or `null`), with the check result, tree fingerprints, changed paths, open steps, advisory state, and classified steps. The record is saved in the session log and published as the `run_record` RPC event, but is not in RPC history or a resumed session's transcript. Host mode has no gate and produces no record.

For a verified passes step the contract is: **Axon observed this exact command line launch from the repository root and end with this result, and observed no qualifying file change since it was launched.** Newly ticked `Run` steps are passes steps unless marked `Expected: fails`; `Capture` steps name a file under `docs/evidence/`. Passes states are `verified`, `stale`, `failed`, `still running`, `no matching command`, or `evidence incomplete`. Fails steps are `verified`, `no matching failure`, or `evidence incomplete`; capture steps are `present`, `stale`, or `missing`. The record's `advisory` is `none`, `queued`, or `delivered`.

A run step matches only a launch from the same canonical repository root with the exact command line, after hooks and before `bash.prefix`; outcomes under the prefix count. Axon does not interpret shell syntax or prove which program ran. For example, a plan that names `false || true` can verify that hidden failure as a successful command line. Name commands that expose failures. A fails step needs an observed exit other than 0, 126 or 127. Only successful `edit` and `write` changes inside the worktree invalidate evidence. Shell-created changes are not observed, and external inputs can change without invalidating a result. Plan files and files inside the repository's real `docs/evidence/` directory do not make evidence stale; `docs/evidence/` must not be a symbolic link and must resolve to that exact location under the resolved repository top. Otherwise no files there are exempt and capture steps report `missing`. Capture steps check the file's location, size and modification time, not what it shows.

Use a separate capture step for each variant. Axon does not expand `*` or `{light,dark}`. After final edits, run the command as written and regenerate both files:

```md
- [ ] Run `./scripts/check.sh`. Expected: passes.
- [ ] Capture `docs/evidence/home-light.png`. Expected: light home screen.
- [ ] Capture `docs/evidence/home-dark.png`. Expected: dark home screen.
```

The transcript distinguishes a missing project check from missing evidence. Its evidence counts group `verified` and `present` as satisfied, keep failed and stale separate, and group other states as unverified. Omitted steps and incomplete observations are flagged separately. JSON keeps the detailed states.

### Attempts

The model gets at most `check.maxAttempts` failed gates per pending work, 3 by default. A failed check and an open-steps message each count as one. When the last one fails, the run ends, the pending work ends, and a notice says how many attempts failed. In the interactive interface, the status line then shows a red `checks failing` segment until a later gate passes or the working directory changes. Stop hook continuations have their own limit and don't count here.

### Check settings

| Key | Type | Default | Meaning |
|---|---|---|---|
| `check.maxAttempts` | number | `3` | Failed gates (checks and open-steps messages) per pending work before the run ends. |
| `check.timeout` | number | `600` | Seconds a check may run. |

A missing or `0` value uses the default.

### Check results

`axon ask` runs only checks that are global or approved in `state.json`. Without `--json`, it prints `check: <result>` to standard error when the result isn't `none`, so a run with no `Check:` line prints no such line even when the plan step gate ran. With `--json`, the `check` key reports the last gate result:

```json
{ "check": { "command": "./check.sh", "result": "failed", "steps": "none", "failedAttempts": 3, "openSteps": [] } }
```

| `result` | Meaning |
|---|---|
| `none` | No instruction file names a check, or no gate fired. |
| `unchanged` | The gate fired, but the work changed nothing. |
| `passed` | The check passed. |
| `failed` | The attempts ran out with the check failing. |
| `not-approved` | A project check isn't approved in `state.json`. |
| `declined` | You chose "Don't run" or dismissed the approval question (interactive sessions only). |
| `cancelled` | The check was cancelled. |
| `waiting` | The check didn't run because open plan steps used up the attempts. |

`steps` reports the plan step gate: `none` (no box changed), `passed`, or `open` (the attempts ran out with steps open, listed in `openSteps`).

When the attempts ran out in either gate, `axon ask` still prints the reply and exits with status 3.

## Scope controls

Read-only mode refuses file edits. The file-scope fence and read-only streak reminder advise the model without blocking calls. None of these controls is a sandbox.

### Read-only mode

Type `/ro` to turn read-only mode on, and `/ro` again to turn it off. A notice says which, and the status line shows a yellow `ro` segment while the mode is on. `/ro` works during a run; the change applies from the next tool call. Start a non-interactive session in read-only mode with `axon ask --ro`. While the mode is on:

- **`edit` and `write` are refused.** This includes calls inside `codemode`. Axon refuses new calls before hooks run and rechecks the mode before a call writes.
- **`bash` is checked, not refused.** A review still needs to run tests and `git diff`. The session's `bash` calls run one at a time, including those inside `codemode`, and `axon` takes a snapshot of `git status` before and after each one. When a command changed files, its result tells the model which paths changed and to stop changing files, and you see the notice `` `bash` changed files in read-only mode: <command> ``.
- **Other tools aren't restricted.** MCP tools, `task_stop`, `web_search`, and `fetch_content` run as usual. `axon` can't tell whether an MCP tool changes something.

#### Limits of the `bash` check

- Changes to files that git ignores aren't detected.
- Outside a git repository, nothing is detected.
- A change made at the same moment by something else, such as a background command or a subagent started before the mode, is reported as if the command made it.

#### Persistence

The model learns about mode changes with its next request. Axon saves the mode in the session log. Resume and `/restart` keep a saved mode. `/new` and `/handoff` start with it off. A subagent takes the session's mode when it spawns or resumes and keeps it until that run ends.

### File-scope fence

When a prompt assigns a task of a plan under `docs/plans/`, that task's `**Files:**` line becomes the run's fence. An `edit` or `write` outside it still goes through, and its result reminds the model: `` `<path>` is outside the Files line of Task <N> in <plan>. Record a deviation in the plan. `` The reminder appears once per path per fence. For a call inside `codemode`, it arrives on the `codemode` result. Edits inside the fence get nothing, and the fence never refuses a call.

#### Which prompts set a fence

A prompt is what you send, after skill and template expansion, the prompt of an `Agent` call, or, for a resumed subagent, the first user message of its session. Steering messages, follow-ups, and injected messages don't count. A prompt sets a fence when all of these hold:

- It names exactly one plan: a code span or a word, with trailing `.,;:)` removed, that ends in `.md` and lies under `docs/plans/` at the top of its git repository. Relative paths resolve against the session's directory after any `/cd`, or a subagent's directory. Symbolic links are resolved.
- It names exactly one task number as `Task <N>`, in any case, as often as you like. `Task 3` matches the heading `### Task 3:` or `### Task 3 `, never `### Task 30`.
- The plan's task has a `**Files:**` line with at least one code span.

In every other case no fence is set, and the prompt runs as usual.

#### What the fence holds

- The code spans on the Files line, with a `:<lines>` suffix such as `:10-20` removed, resolved against the repository top.
- A path ending in `/` covers everything below it.
- A path with `*`, `?`, or `[` is a glob matched per path segment: `internal/core/*.go` holds `internal/core/event.go` but not `internal/core/sub/x.go`. `**` matches any number of segments.
- Everything under the repository's `docs/plans/`, where results, deviations, and task notes are recorded.

#### Lifetime

- A later prompt that sets a fence replaces the earlier one and forgets which paths were reminded about. A prompt without one keeps the current fence.
- `/new` and `/handoff` start without a fence.
- A subagent's fence comes from its own prompts, never from the session's. A resumed subagent rebuilds it from its first user message, since `Continue where you left off.` names no task.
- The fence isn't saved in the session file, and changes made through `bash` aren't fenced.

### Read-only streak reminder

`axon` counts the read-only tool calls a session makes in a row. When the count reaches a multiple of `nudges.readOnlyStreak` (25 by default), that call's result reminds the model: `<N> read-only calls in a row. Start the change or give the answer; if more reading is needed, say what is missing.` For a call inside `codemode`, the reminder arrives on the `codemode` result.

- **What counts:** `image`, `read`, `grep`, `find`, `ls`, and `multi_grep`, also inside `codemode`, and `bash` commands whose every command word is `rg`, `grep`, `fd`, `find`, `ls`, `cat`, `head`, `tail`, `wc`, `tree`, or `git` with `log`, `show`, `diff`, `status`, `grep`, or `blame`. The command words are the first word and each one after `|`, `&&`, `||`, `;`, `&`, or a line break. A command with `$(…)`, backticks, or output redirection to a file doesn't count.
- **What neither counts nor resets:** `codemode` itself, `context_recall`, `ask_parent`, and `get_subagent_result`.
- **What resets:** any other tool call, and the end of a run.
- Calls are counted in the order the model made them, once a reply's results are in. Calls inside `codemode` are counted in the order they finished, at the `codemode` call's place in the reply.
- The reminder applies to the main session and to subagents whose tools include `edit` or `write`. Subagents without them, such as review and exploration agents, are never reminded. Read-only mode doesn't change it.

Turn the reminder off with `0`:

```json
{ "nudges": { "readOnlyStreak": 0 } }
```

The [run summary](tools.md#run-summary) shows how many tool calls were reads and how many were `codemode` scripts, and `axon ask --json` reports them as `read_calls` and `scripts`.
