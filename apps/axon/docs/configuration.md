# Configuration

Axon's own settings control only what you see. Models, credentials, tools and limits belong to Callosum.

## Config directory

Axon reads its files from `$AXON_HOME`, or from `~/.axon` if you don't set `AXON_HOME`. All of them are optional.

| Path | Contents |
|---|---|
| `settings.json` | The settings below. |
| `history.jsonl` | Prompt history, for the Up key. |
| `mcp.json` | [MCP servers](extending.md#mcp-configuration). |
| `mcp-auth.json` | OAuth credentials for HTTP MCP servers. Keep this file private. |

Other files from native Axon, such as `connection.json`, `hooks.json`, `sessions/` and `agents/`, are not used.

Conversations are saved by Callosum under `CALLOSUM_HOME`, `~/.callosum` by default.

## Models and connection

Run `callosum soma connect` to connect. Callosum's [configuration](../../../docs/cli.md#headless-commands) decides the default model and effort. Use `/model`, `/effort`, `--model` or `--effort` to choose others for one terminal; Axon doesn't save the choice.

A host that Axon starts gets only `HOME`, `USER`, `PATH`, `TMPDIR`, `LANG` and `CALLOSUM_HOME` from your shell. It doesn't see `SOMA_URL`, `SOMA_TOKEN` or `CALLOSUM_EFFORT`. Use `callosum soma connect` or Callosum's configuration files instead, or start the host yourself.

## Settings reference

| Key | Type | Default | Meaning |
|---|---|---|---|
| `statusLine` | array of strings | `cwd`, `git`, `context`, `background`, `subagents`, `cost`, `elapsed` | The [status line](interface.md#status-line) segments, in order. |
| `header` | boolean | `true` | `false` hides the logo and build on the start screen. |
| `theme` | string | `"auto"` | `"auto"`, `"light"` or `"dark"`. See [Theme and colors](interface.md#theme-and-colors). |
| `accent` | string | `"#A78BFA"` | The accent color as `"#RRGGBB"`. |
| `icons` | string | `"none"` | `"nerd"` adds a Nerd Font branch icon to the status line. |
| `mouse` | boolean | `true` | `false` leaves the mouse to the terminal. The wheel then doesn't scroll the transcript. |
| `highlight` | boolean | `true` | `false` turns off syntax highlighting. |
| `mermaid` | boolean | `true` | `false` shows the source of Mermaid diagrams. |
| `images` | boolean | `true` | `false` shows Markdown images as `[image: alt]`. |
| `links` | boolean | `true` | `false` draws links without terminal hyperlinks. |
| `runSummary` | boolean | `true` | `false` hides the [summary lines](tools.md#run-summary) after a run. |
| `showThinking` | boolean | `true` | `false` hides reasoning. It has no visible effect today, because Axon doesn't show the reasoning of Callosum runs. |

`/scoped` saves the model selection as `enabledModels`. If none of those models are available, `/model` shows the full catalog.

Other keys from native Axon have no effect, including `defaultModel`, `defaultThinking`, `bash`, `search`, `context` and `subagents`. A file that isn't valid JSON stops Axon from starting.

## Rendered fetches

To enable `axon fetch --render`, set both variables in the environment that runs `axon`:

| Variable | Value |
|---|---|
| `AXON_KITESURF_ACCOUNT_ID` | Your Cloudflare account ID. |
| `AXON_KITESURF_API_TOKEN` | Your Cloudflare API token for Kitesurf Quick Actions. |

Ordinary fetches work without them. Rendered fetches send the requested URL to Cloudflare, which processes the page. [Cloudflare Kitesurf](https://developers.cloudflare.com/browser-run/kitesurf/) is in beta; availability and limits can change. See [Fetch page content](tools.md#fetch-page-content).
