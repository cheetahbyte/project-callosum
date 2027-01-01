# Configuration

## Config directory

Axon reads `settings.json` from `$AXON_HOME`, or from `~/.axon` if you don't set `AXON_HOME`. Settings are optional.

## Providers and models

Soma manages provider credentials and publishes the models available to you. Configure providers, including subscription logins, on the Soma server. Axon ignores local `models.json` catalogs.

1. Replace `SOMA_URL` with your Soma server's URL and run:

   ```sh
   axon login SOMA_URL
   ```

2. Sign in in your browser. If the server doesn't support OAuth, enter your token when prompted.
3. Choose a model from the list.

Use `axon login --device SOMA_URL` if you need to open the sign-in page on another device. For scripted login, set `SOMA_TOKEN` in the environment. Replace `PROVIDER/MODEL` with an ID from the server:

```sh
axon login --model PROVIDER/MODEL SOMA_URL
```

You can pass `--token TOKEN` instead of `SOMA_TOKEN`. Replace `TOKEN` with your Soma token. Prefer the environment variable to avoid exposing your token in shell history or the process list.

A `defaultModel` in `settings.json` overrides the login selection. In a session, use `/model` to switch models. In a local session, use `/model refresh` to refresh the catalog.

## Settings reference


All keys are optional.

| Key | Type | Default | Meaning |
|---|---|---|---|
| `defaultModel` | string | selected at login | The model to start with, as `provider/model`. |
| `defaultLeadModel` | string | parent's current model | Default model for new root subagents spawned with `can_delegate: true`. Use a `provider/model` reference. |
| `defaultWorkerModel` | string | parent's current model | Default model for other new subagents, including root direct workers and workers delegated by leads. Use a `provider/model` reference. |
| `defaultThinking` | string | none | The thinking level to start with. |
| `enabledModels` | array of strings | none | The models that Ctrl+P switches between, in this order. `/model` lists every model, these first within each provider. Set it with `/scoped`, which rewrites `settings.json` with two-space indentation and keeps the other keys. |
| `showThinking` | boolean | `true` | Set to `false` to hide reasoning summaries. |
| `statusLine` | array of strings | `cwd`, `git`, `context`, `background`, `subagents`, `cost`, `elapsed` | The status line segments, in order. See [Interface](interface.md#status-line). The default leaves out `model` and `thinking`, because the hint row already shows them. |
| `header` | boolean | `true` | Set to `false` to hide the logo and version on the start screen. |
| `theme` | string | `"auto"` | `"auto"`, `"light"`, or `"dark"`. See [Interface](interface.md#theme-and-colors). |
| `accent` | string | `"#A78BFA"` | The accent color as `"#RRGGBB"`. |
| `icons` | string | `"none"` | `"nerd"` adds a Nerd Font branch icon before the branch name in the status line. `"none"` shows text only. |
| `mouse` | boolean | `true` | Set to `false` to turn off mouse reporting, so that you can select text without a modifier key. The mouse wheel then does not scroll. |
| `highlight` | boolean | `true` | Set to `false` to turn off syntax highlighting of code. |
| `mermaid` | boolean | `true` | Set to `false` to show the source of mermaid diagrams instead of drawing them. |
| `images` | boolean | `true` | Set to `false` to show Markdown images as `[image: alt]` text even in terminals that can draw them. See [Images](interface.md#images). |
| `links` | boolean | `true` | Set to `false` to draw links as plain text, without terminal hyperlinks. See [Rendering](interface.md#opening-links). |
| `runSummary` | boolean | `true` | Set to `false` to hide the summary lines after a run, in both transcript views. See [Tools](tools.md#run-summary). |
| `bash` | object | none | Settings for the `bash` tool: See [Bash settings](#bash-settings). |
| `paths` | object | none | Extra directories for `skills`, `agents`, and `prompts`. See [Skills and prompt templates](extending.md#skills-and-prompt-templates) and [Subagents](extending.md#definitions). |
| `context` | object | see [Context](#context-settings) | Thresholds for collapsing and compaction. |
| `check` | object | see [Checks](extending.md#check-settings) | `maxAttempts` (default `3`) and `timeout` in seconds (default `600`) of the check that runs before the work ends. |
| `nudges` | object | see [Staying in scope](extending.md#read-only-streak-reminder) | `readOnlyStreak` (default `25`): the number of read-only calls in a row after which the model is reminded to act, and again at each multiple. `0` turns the reminder off. |
| `search` | string | `"auto"` | `"auto"`, `"fsearch"`, or `"builtin"`. See [Search with fsearch](tools.md#search-with-fsearch). |
| `changeDirectory` | boolean | `false` | Offers the `change_directory` tool and `/cd` command. See [Tools](tools.md#working-directory). |
| `cdSearchRoot` | string | `"/"` | The directory that `/cd` completion searches for a bare name such as `/cd axon`. Empty or absent searches the whole disk. `~` expands, and a relative path is taken from the session directory, so it stays fixed after `/cd`. A path with a parent, such as `./ax` or `~/Developer/ax`, searches that parent instead. Used only with `changeDirectory` and fsearch; manual `/cd` and the search tools ignore it. See [Directory completion](commands.md#directory-completion). |
| `codemode` | boolean | absent | `true` always offers the `codemode` tool, `false` never does. When the key is absent, it is offered when an MCP server may have `codemode` tools. See [Codemode](extending.md#when-codemode-is-offered). |
| `agentNames` | array of strings | built-in adjective–name pairs | Custom subagent names, such as `["Ada", "Grace"]`, used without added adjectives. Without usable custom names, Axon combines 64 short adjectives with 32 bot names, such as `Brisk Mochi`. Names are chosen from the agent's ID, so they stay stable on resume; collisions remain possible. See [Interface](interface.md). |
| `subagents` | boolean | `true` | `false` removes the `Agent`, `get_subagent_result`, `steer_subagent`, and `answer_subagent_question` tools and loads no agent definitions, so the model does all work itself. See [Subagents](extending.md#turn-subagents-off). |

For new subagents, model precedence is: explicit `Agent` call, agent definition, role default, then parent's current model. An unavailable or unlisted definition or role default falls through to the next choice. An unavailable explicit call model fails unless it matches exactly one available model. Resuming a subagent keeps its original model; these defaults don't change it.

For example, set separate defaults in `settings.json`:

```json
{
  "defaultLeadModel": "provider/lead-model",
  "defaultWorkerModel": "provider/worker-model"
}
```

Replace `provider/lead-model` and `provider/worker-model` with available model references from your Soma server.

## Bash settings

The `bash` object has five keys:

| Key | Type | Meaning |
|---|---|---|
| `prefix` | string | A command that wraps every command of the `bash` tool: `axon` runs `<prefix> bash -c '<command>'`, so loops, conditionals, and chains such as `cd x && make` run whole under the prefix. It is not added when the command already starts with it. |
| `prefixSkip` | array of strings | Commands that start with one of these strings get no prefix. |
| `env` | object | Environment variables added to the environment of every command. |
| `backgroundAfter` | number | Seconds a foreground command runs before it moves to the background. Default `30`; `0` turns the move off. A call can override it with `to_background_after`. See [Background commands](tools.md#background-commands). |
| `compress` | boolean | Send the model a [trs](https://github.com/dPeluChe/trs) summary of a command's output instead of the output itself. Default `true`; `false` turns it off. |

By default, the `bash` tool passes the output of commands that trs has a parser for, such as `git diff`, `git status`, `go test`, `cargo build`, `find`, and `ls`, to `trs parse`. It sends the summary when it is smaller, and saves the full output to a file named in the footer. The command itself runs unchanged. Output of a failed command stays raw, except for builds and linters. Commands with pipes or redirects, `grep` and `rg`, and commands trs has no parser for are not compressed. `trs` must be on `PATH`; without it, the output stays raw.

## Rendered fetches

To enable `axon fetch --render` or `fetch_content` with `render: true`, set both variables in the environment that starts `axon`:

| Variable | Value |
|---|---|
| `AXON_KITESURF_ACCOUNT_ID` | Your Cloudflare account ID. |
| `AXON_KITESURF_API_TOKEN` | Your Cloudflare API token for Kitesurf Quick Actions. |

These dedicated names make rendering an explicit opt-in. There are no settings keys, login commands, credential storage, or permission prompts for Kitesurf. Ordinary fetches work without these variables.

Rendered fetches send the requested URL to Cloudflare, which processes the page. [Cloudflare Kitesurf](https://developers.cloudflare.com/browser-run/kitesurf/) is in beta and free within per-account limits; availability and limits can change. See [Fetch page content](tools.md#fetch-page-content) for behavior and continuation requirements.
## Files on disk

Paths in this table are relative to the config directory.

| Path | Contents |
|---|---|
| `settings.json`, `hooks.json`, `mcp.json` | Settings, hooks, and Model Context Protocol (MCP) servers. |
| `connection.json` | Soma URL, bearer token, and selected default model. Keep this file private. |
| `mcp-auth.json` | OAuth credentials for HTTP MCP servers. Keep this file private. |
| `state.json` | Remembered thinking levels, recent sessions per directory, and approved project checks. |
| `history.jsonl` | Prompt history. |
| `sessions/` | Session logs grouped by session directory. The first message creates a JSON Lines log. Handoff documents and `.blobs` directories sit beside the logs. |
| `cache/mcp/`, `cache/fsearch.json` | Cached MCP tool lists and fsearch tool schemas. |
| `AGENTS.md`, `APPEND_SYSTEM.md` | Global instructions for the model. |
| `skills/`, `prompts/`, `agents/` | Skills, prompt templates, and subagent definitions. |

## Context management

Context is the input the model receives. Collapsing and compaction reduce that input without deleting the original messages from the session log.

### Collapsing

After the context passes `collapsePercent` of the model's window, Axon replaces eligible older tool results with short stubs. The model can retrieve a result with `context_recall`. The newest replies and smaller results stay in full.

### Compaction

When the context comes within `reserveTokens` of the window, the model summarizes the older conversation. The latest messages stay unchanged up to `keepRecentTokens`. If the provider rejects a request as too large, Axon compacts once and retries. If the retried request fails, the run ends with an error.

Use `/compact` to compact on demand. Add optional instructions to tell the summary what to keep. Esc cancels the request. Summary usage counts toward the session cost, including failed requests.

### Handoff

Use `/handoff` to start a new session from a handoff document instead of compacting the current session. Add optional instructions to focus the document. Axon saves it next to the original log and sends it as the new session's first message. It lists files changed by `write` or `edit`, not changes made through `bash`.

The new session keeps the working directory, model, and thinking level. The original session stays available to resume. Axon refuses handoff while a run or subagent is active. Esc or a failed request leaves the original session unchanged.

### Directory instructions

The system prompt loads `~/.agents/AGENTS.md`, then `AGENTS.md` in the config directory. It searches from the filesystem root to the working directory and loads the first nonempty `AGENTS.override.md`, `AGENTS.md`, or `CLAUDE.md` in each directory. It includes each resolved path once.

If `changeDirectory` is enabled, switching directories injects newly applicable instructions into the conversation without changing the system prompt. Compaction retains instructions for the current directory. If you return to a directory whose instructions left the context, Axon injects them again.

### Context settings

Set these keys in the `context` object in `settings.json`. Missing or zero values use the defaults.

| Key | Default | Meaning |
|---|---|---|
| `collapsePercent` | `75` | Percentage of the model window at which collapsing starts. Set to `100` or more to disable collapsing. |
| `collapseKeepTurns` | `8` | Number of recent replies whose tool results stay in full. |
| `collapseMinBytes` | `2048` | Only results larger than this many bytes are eligible. |
| `reserveTokens` | `16384` | Space reserved in the model window. Compaction starts when context reaches the reserve. |
| `keepRecentTokens` | `20000` | Recent tokens to keep unchanged. A small context window can reduce this amount. |

Use `/context` to see estimated tokens by category, collapsed result counts, and available space. Images count as 1,200 tokens each in Axon's estimates.

See [Hooks](extending.md#hooks) for `PreCompact` and `SessionStart`. Subagents collapse and compact without compaction hooks.
