# Axon TUI

Axon TUI (`axon`) is the interactive terminal interface for Callosum. Callosum owns execution, tools, permissions, recovery, model access, and saved conversations; Axon connects over the public Go SDK (`client/`) and owns presentation, editing, display settings, MCP configuration/sign-in, and the standalone `search`/`fetch` commands. There is no fallback engine—if `callosum` is missing from `PATH` or the host cannot start, Axon explains why and exits.

## Usage & CLI

```sh
axon [--read-only] [-c | --resume ID] [--model PROVIDER/MODEL] [--effort LEVEL]
```

- `axon` starts a conversation in the current directory (joining or starting `callosum host serve` from `PATH`). Optional: `fd` for `.gitignore`-aware `@` file completion; `gh` for PR links in the status line.
- `-c` continues the latest Callosum conversation in the directory; `--resume ID` continues a specific one. `--read-only` starts with `/ro` enabled. `--callosum` is a no-op alias.
- `axon search [--limit N] QUERY...` searches DuckDuckGo (default 8, max 20).
- `axon fetch [--render] [--offset N] URL...` fetches up to 10 pages as Markdown (2,000 lines / 50 KiB limit; GitHub-aware via `GITHUB_TOKEN`; `--render` uses Cloudflare Kitesurf via `AXON_KITESURF_ACCOUNT_ID` and `AXON_KITESURF_API_TOKEN`, 30 s deadline).
- `axon mcp list` lists enabled MCP servers; `axon mcp login SERVER` runs OAuth (dynamic registration + PKCE S256) and saves tokens in `$AXON_HOME/mcp-auth.json`.
- `axon version` prints the build. Removed native commands (`login`, `update`, `ask`, `attach`, `guest`, `host`, `rpc`) exit 2 with migration guidance.

## Slash Commands & Keys

### Slash Commands

| Command | Action |
| --- | --- |
| `/model`, `/model refresh`, `/scoped` | Pick a model, refresh the Callosum catalog, or filter models shown in `/model` and Ctrl+P |
| `/effort` | Pick a supported reasoning effort |
| `/cd [PATH]` | Switch to another workspace while idle (or return to the starting directory) |
| `/new`, `/resume` | Start or pick a Callosum conversation in this workspace |
| `/ro` | Toggle read-only mode (`list`, `read`, `find`, `grep` only) for turns you start |
| `/mcp` | List enabled MCP servers and press `p` to probe one through the host |
| `/btw QUESTION` | Ask a separate, tool-free side question about the current conversation |
| `/compact [instructions]`, `/handoff [instructions]` | Summarize context in place, or hand off to a fresh linked conversation |
| `/context`, `/tasks`, `/agents` | Inspect context bytes/usage, background commands (`output`/`stop`), or active delegated runs |
| `/skill:NAME` | Activate up to 4 skills from `~/.agents/skills` or `.agents/skills` for one prompt |
| `/restart`, `/detach`, `/quit` | Restart Axon or return to the shell without stopping active host work |

### Key Bindings

- **Send & follow-ups:** `Enter` sends (or steers during a run, max 16 KiB); `Alt+Enter` queues a follow-up in this terminal; `Alt+Up` recalls unsent follow-ups; `Shift+Enter`/`Ctrl+J` inserts a newline; `Ctrl+G` edits in `$VISUAL`/`$EDITOR`.
- **Navigation & view:** `Ctrl+O` toggles quiet (collapsed tool rows) vs. detailed transcript; `Ctrl+F` searches the loaded transcript; `Ctrl+P` cycles `/scoped` models; `Shift+Tab` cycles effort; `@` completes files; `/` opens commands; `Ctrl+V` or drag/drop attaches up to 8 images (PNG/JPEG/GIF/WebP, ≤ 5 MB).
- **Stop & leave:** `Esc` or `Ctrl+C` during a run cancels it; `Ctrl+E` at an empty prompt detaches (with a draft, moves to end of line); `Ctrl+D` or double `Ctrl+C` at an empty prompt quits. Supports OSC 52 copy, OSC 7501 status, OSC 7577 resume, Mermaid ASCII rendering, and kitty graphics images.

## Configuration & MCP

Files live in `$AXON_HOME` (default `~/.axon`): `settings.json`, `history.jsonl`, `mcp.json`, and `mcp-auth.json`. Conversations live in `$CALLOSUM_HOME`.

- **`settings.json` keys:** `statusLine` (`cwd`, `git`, `context`, `background`, `subagents`, `cost`, `elapsed`, `cache`, `mcp`, `model`, `thinking`), `header`, `theme` (`auto`/`light`/`dark`), `accent`, `icons` (`none`/`nerd`), `mouse`, `highlight`, `mermaid`, `images`, `links`, `runSummary`, `showThinking`, and `enabledModels` (saved by `/scoped`).
- **MCP:** merges `~/.agents/mcp.json` and `$AXON_HOME/mcp.json` (`command`/`args`/`env` for stdio, `url`/`headers` for Streamable HTTP; no SSE, no `${NAME}` expansion in Callosum host turns, no project-local `mcp.json`). The host launches servers lazily per turn and refreshes OAuth tokens in place.

## Architecture & Development

- **Invariants:** idle is silent (all goroutines block on channels/reads—no idle tickers or polling); bounded transcript ring (5,000 lines / 4 MiB, single render for both quiet and detailed views); event-loop-owned UI state; untrusted output sanitized; Program Resume Protocol token stripped from child env.
- **Checks:** run `./apps/axon/scripts/check.sh` (or `--affected`) from the repo root, or `go run ./scripts/welcome-preview` inside `apps/axon`.
