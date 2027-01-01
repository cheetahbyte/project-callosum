# Commands

## Command line

```sh
axon [--read-only] [-c | --resume ID] [--model PROVIDER/MODEL] [--effort LEVEL]
```

| Command or flag | Action |
|---|---|
| `axon` | Start a conversation in the current directory. |
| `-c` | Continue the latest Callosum conversation of this directory. |
| `--resume ID` | Continue the conversation with this full ID. It must belong to this directory. Don't combine with `-c`. |
| `--model PROVIDER/MODEL` | Use this model for prompts sent from this terminal. |
| `--effort LEVEL` | Use this thinking level: `off`, `minimal`, `low`, `medium`, `high` or `xhigh`. |
| `--read-only` | Start with `/ro` enabled. |
| `--callosum` | Accepted for compatibility. It changes nothing. |
| `axon search [--limit N] QUERY...` | [Search the web](tools.md#search-the-web). |
| `axon fetch [--render] [--offset N] URL...` | [Fetch pages as Markdown](tools.md#fetch-page-content). |
| `axon mcp list` | [List enabled MCP servers](extending.md#list-servers). |
| `axon mcp login SERVER` | [Sign in to an HTTP MCP server](extending.md#sign-in-to-an-http-server). |
| `axon version` | Print the build. |

Interactive mode needs a terminal and `callosum` on `PATH`. Axon joins the Callosum host of the directory or starts one. Without `--model` and `--effort`, Callosum's configuration decides.

Invalid arguments exit with status 2. A session that can't open exits with status 1.

## Removed commands

These exit with status 2 and an explanation:

| Removed | Use instead |
|---|---|
| `axon login` | `callosum soma connect` |
| `axon update` | The way you installed Axon, such as [Homebrew](../../../docs/homebrew.md#update). Axon never updates itself. |
| `axon ask` | `callosum` with a [prompt](../../../docs/cli.md#headless-commands), or a legacy Axon binary. |
| `axon attach`, `guest`, `host`, `rpc` | A legacy Axon binary. |
| `--direct`, `--separate-host`, `--headless`, `--stdio`, `--ro`, `--grace` | A legacy Axon binary. |

## Slash commands

Type `/` at the start of a message to list the commands and skills. See [completion keys](interface.md#completion-menu).

| Command | Action |
|---|---|
| `/model` | Pick a model. Type to filter. Not available during a run. |
| `/model refresh` | Read the model catalog from Callosum again. |
| `/scoped` | Choose which models appear in `/model` and Ctrl+P. Space toggles a model, Enter saves and Esc cancels. |
| `/effort` | Pick a thinking level that the model supports. Not available during a run. |
| `/cd PATH` | Open a fresh conversation in another workspace while idle. Keep the model, effort and read-only mode. Esc cancels the switch. |
| `/cd` | Return to the directory where Axon started or last restarted. |
| `/new` | Start a new conversation with the same model and thinking level. Waits for the current run: during one, Axon asks you to try again later. |
| `/resume` | Pick another conversation of this directory. Waits for the current run in the same way. |
| `/ro` | Toggle read-only mode for turns you start. Wait for any active or unconfirmed turn to settle first. |
| `/mcp` | [List and probe MCP servers](extending.md#in-a-session). |
| `/btw QUESTION` | Ask a separate, tool-free question about the current conversation, even during a run. Esc cancels only the question. |
| `/compact [instructions]` | Summarize earlier turns for future requests in this conversation. The original history stays readable. |
| `/handoff [instructions]` | Summarize the conversation and start a linked one that immediately continues the work. |
| `/context` | Inspect saved context by category in bytes and the last request’s reported token usage, including cache reads and writes. |
| `/tasks` | List this conversation’s background commands among the workspace’s 50 most recent jobs. Enter shows the last 64 KiB of output; Ctrl+X stops a running command. |
| `/tasks output ID`, `/tasks stop ID` | Read or stop a listed command by ID or a unique prefix of at least four characters. |
| `/agents` | Show the [delegated runs](callosum.md#delegated-runs) that are working. Read-only. |
| `/restart` | Restart the Axon program and reconnect to the conversation. Settings are read again. The current model and level are kept. |
| `/detach` | Return to the shell. |
| `/quit` | Return to the shell, and tell a terminal that offers to resume programs that you are done. |
| `/skill:NAME` | Use a [skill](extending.md#skills) for this prompt. |

`/restart`, `/detach` and `/quit` never stop accepted work: the Callosum host keeps running it. Axon prints `Resume with: axon --resume ID` after `/detach` and `/quit`. To stop a run, press Esc first. If follow-ups are waiting in this terminal, the first attempt to leave only warns, because leaving drops them.

Use `/compact` and `/handoff` when the conversation and its delegated work are idle. Esc cancels summarization. Both use the saved model; summary usage is not included in the displayed cost. `/compact` keeps the existing context if the summary would not be smaller.

Any other text that starts with `/` goes to the model as an ordinary prompt.
