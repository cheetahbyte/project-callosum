# Tools

## Built-in tools

| Tool | What it does |
|---|---|
| `edit`, `grep`, `find`, `image` | Replace exact text, search content and paths, or view PNG, JPEG, GIF and WebP images. Use Bash to read or create text files and list directories. See [Search with fsearch](#search-with-fsearch). |
| `bash` | Runs a command and waits for it, 120 seconds by default and 600 at most. A command that runs longer than 30 seconds moves to the background. See [Background commands](#background-commands). |
| `change_directory` | Changes the working directory from the next reply. Offered only with `changeDirectory` enabled. See [Working directory](#working-directory). |
| `task_stop` | Stops a background command. See [Background commands](#background-commands). |
| `codemode` | Runs a Starlark script that calls tools and returns only its output. See [Codemode](extending.md#codemode). |
| `Agent`, `get_subagent_result`, `steer_subagent`, `answer_subagent_question` | Start and manage subagents. See [Subagents](extending.md#subagents). |
| `context_recall` | Returns the original output of a collapsed tool result. See [Context management](configuration.md#context-management). |
| `ask_user_question` | Asks you questions. See [Questions](#questions). |

When Bash is available, the model uses `ls`, `axon search`, and `axon fetch` through Bash. In a Bash tool call, `"$AXON_BIN"` runs the current Axon binary even if it isn't on `PATH`. These commands use Bash hooks, not native web tool hooks. The default menu no longer includes `read`, `write` or `ls`. Update local codemode scripts to use `tools.bash` for text and `tools.image` for images. Explicit subagent allowlists and the guest protocol retain the legacy tools. Shell file access runs Bash hooks, not Read or Write hooks; image calls run Read hooks.

### Search the web

Run `axon search "query"` to search DuckDuckGo. Quote each query separately. Use `--limit` to change the number of results per query (default 8, maximum 20).

### Fetch page content

Run `axon fetch URL...` to fetch up to 10 pages as Markdown. Use `--offset` to start at a specific line.

If you omit `--render`, fetching stays direct and needs no Kitesurf configuration. Direct fetching understands GitHub repository, file, issue, and pull request URLs, and uses `GITHUB_TOKEN` for GitHub when set.

With `--render`, every URL in the call goes through Cloudflare Kitesurf Quick Actions, including GitHub URLs. Kitesurf runs the page's JavaScript, and `axon` converts the rendered HTML through its existing Markdown converter. For example:

```sh
axon fetch --render https://example.com
```

Both [Kitesurf environment variables](configuration.md#rendered-fetches) must be set. Cloudflare receives the requested URL and processes the page. No permission prompt appears.

The existing URL limit and `offset` apply to rendered fetches. To continue a rendered page, repeat `--render` with the URL and the next `offset`.

Rendered requests have a 30-second overall deadline. They wait for `networkidle2`, a brief period of network quiet, with no custom wait or browser controls. Errors explain what failed and how to address it. There is no silent fallback to direct fetching, another cloud service, or a browser backend.

`axon` adds no local or private-network guards and provides no tunnels. Cloudflare is not guaranteed to reach `localhost` or private-network addresses. `axon fetch` doesn't read PDFs.

### Working directory

`change_directory` takes a required string `path`: absolute, relative to the current working directory, or starting with `~`. It enters that exact directory, not its repository root. Missing directories and files return an error without changing anything. The result names the directory, its git branch when available, and when the change applies.

All tool calls in one reply use the directory that reply started with, including nested script calls. Calls that start subagents or background commands pass them that same directory. From the next reply, bash, relative paths, and default search folders use the new directory. Running subagents and background commands keep their directories. Subagents and codemode scripts cannot call `change_directory`.

The session directory is where the session started. It still owns the log, resume listing, system prompt, and skills. Before each model request, axon saves the working directory if it differs from the last saved one. Switches between requests are not saved individually. With `changeDirectory` enabled, resume restores the saved directory. If it disappears, resume or the next reply returns to the session directory with a notice and a message to the model.

### Background commands

A background command runs while the agent does other work. It gets an id: `bg-1`, `bg-2`, and so on. A command gets there in one of two ways:

- `bash` with `run_in_background: true` detaches the command at once. Use it for servers and watchers, and set `timeout: 0` so the command isn't stopped after the default 120 seconds.
- A foreground `bash` command that still runs after 30 seconds moves to the background with the same process. Its output keeps going to the same file, and its `timeout` keeps counting. Set `to_background_after` on a call to change the 30 seconds for that call. The `bash.backgroundAfter` setting changes it for all calls, and `0` turns the move off.

`bash` takes `command`, `description`, `timeout` in seconds (default 120, `0` for none, at most 600), `run_in_background`, and `to_background_after`.

- The output goes to a `.log` file in the session's `.blobs` directory. The result and the notices give its absolute path; the agent reads it with the `read` tool.
- When the command exits or reaches its timeout, one notice arrives in the conversation. If you are idle, it starts a turn.
- `task_stop` takes a `task_id` such as `bg-1` and stops the command's process group. A stopped command sends no notice.
- `/tasks` opens the local task panel, even with no jobs. Select a job and press Enter to view the end of its log. Press Ctrl+X to stop a running job, or type `/tasks stop TASK_ID`. Replace `TASK_ID` with the job ID.
- The `background` status line segment shows `N background` while commands run.
- Ending the session stops the process group of every command. A command that leaves its process group can survive.
- Subagents and `axon guest` have no background commands. `run_in_background` returns an error there, and commands never move to the background.

### Questions

`ask_user_question` asks you one to four questions, one after another, as choices in a panel above the input box.

| Key | Action |
|---|---|
| Up, Down | Move. |
| Space | Toggles an option in a multiple-choice question. |
| Enter | Answers. Done in a multiple-choice question needs at least one chosen option. |
| A character in the last row | Starts your own answer. |
| Esc | Cancels. |

In `axon ask`, the tool returns an error that says no user is present.

## Search with fsearch

With [fsearch](https://github.com/noahdunnagan/fsearch), `grep` and `find` use an index, and `grep` can search for multiple literal strings with `patterns` instead of `query` when the index supports `multi_grep`. Without fsearch, `grep` and `find` require [ripgrep](https://github.com/BurntSushi/ripgrep) and [fd](https://github.com/sharkdp/fd), respectively.

Set `search` in `settings.json`:

| Value | Effect |
|---|---|
| `"auto"` (default) | Use fsearch when a binary named `fsearch` is on `PATH`. Otherwise use the built-in tools, silently. |
| `"fsearch"` | Require it. When it is missing, or its first handshake fails, `axon` shows a warning at startup and uses the built-in tools. |
| `"builtin"` | Never use it. |

Check the daemon with `fsearch status`. On a first search in a folder, fsearch indexes that folder first. Results include only indexed files and are relative to the working directory. Search calls wait in sequence. If fsearch fails after startup, Axon doesn't switch tools during the session.

The fsearch tool schemas come from the installed version. Axon caches them in `cache/fsearch.json`. Queries can include filters such as `*.go`, `src/`, `!test/`, and `git:modified`. Use `cursor` and `maxResults` to page through results. See [directory completion](commands.md#directory-completion) and [file references](interface.md#file-references) for interactive use.

## Output limits

| Tool | Limit and continuation |
|---|---|
| `read` | Text results include up to 2,000 lines or 50 KiB. Use the `offset` in the footer to continue. |
| `bash` | The model gets a tail of up to 2,000 lines or 50 KiB. If truncated or compressed, the footer names the saved output file when available. |
| `axon fetch`, `fetch_content` | A batch shares a limit of 2,000 lines and 50 KiB. Use the `offset` in the footer to continue a truncated page. |
| fsearch | Axon cuts results at 50 KB. Use `cursor` and `maxResults` to narrow or page through results. |
| `codemode` | See [script limits](extending.md#script-limits). |

These limits apply to results, not to the [model context window](configuration.md#context-management) or the [terminal transcript](interface.md#transcript).

## Tool calls on screen

Each row starts with `▸`: dim while running, green on success, and red on failure. While a run works, running and finished calls show at the end of the transcript. When other output follows, the finished calls collapse. The quiet view, the default, shows one dim activity row for them:

```
▸ 4 reads · 2 searches · 3.1s
```

The row counts calls by kind and ends with the time they spanned. Replayed history leaves out the time. Press Ctrl+O to switch to the detailed view, which shows each call in order, and press it again to switch back.

The quiet view keeps these rows:

- A successful `edit` or `write`, with its diff, where it happened.
- A failed call, unless a later call resolves it: the same tool with identical arguments succeeds, or an edit or write of the same file succeeds.
- A failed check. A passed check shows only in the detailed view.

Slow calls show their duration.

### Header and result

Click the header to view the saved result. An activity row opens its first call's result. The panel shows the full command or script when the header abbreviates it. If a tool truncated its result before saving it, follow its continuation instructions or open the referenced output file.

A failed call shows up to five error rows. An `edit` shows a diff of up to 20 rows, with removed lines in red and added lines in green. This display doesn't change the tool result sent to the model.

### Codemode calls

A `codemode` row shows the script's wall time and its output. Nested calls appear indented with their own markers. Their results aren't printed in the transcript.

## Working indicator

During a run, the working indicator shows the current activity and elapsed time. It can also show output tokens after the first complete reply. At an idle prompt, the indicator doesn't run.

## Run summary

When a run ends and the prompt returns, the quiet view shows one dim outcome line with the parts that are known:

```
✓ Check passed · +1 −1 · 8.4s
```

It names an interruption or failure, the last check, the edited lines, and the wall time. A run that ended normally without a check or an edit gets no line.

The detailed view shows the full summary instead:

```
✓ 1m 23s · 14 tools (9 reads) · 2 subagents · 3 scripts · 48.2k in (87% cached) · 2.1k out (1.4k reasoning) · $0.042 · 6 requests
```

| Part | Meaning |
|---|---|
| Marker | `✓` for a normal end, `■ interrupted` after Esc or Ctrl+C, `✗ failed` when the run ended with an error. The error is still printed above the line. The marker keeps a dimmed green, yellow, or red. |
| Time | The wall time from your Enter, or from the notice that started the turn, to the end: model requests, tools, hooks, and retries. It reads `0.8s`, `12s`, `1m 23s`, or `1h 02m`. |
| `tools` | The tool calls of the run, except `Agent` calls, which count as `subagents`. The calls a script makes through `codemode` count as well as the `codemode` call. The tool calls a subagent makes itself do not count. Both counts are left out when zero. |
| `reads` | How many of the counted tool calls only read: `read`, `grep`, `find`, `ls`, `multi_grep`, and `bash` commands that only read, by the rule of the [read-only streak](extending.md#read-only-streak-reminder). Left out when zero. |
| `scripts` | The `codemode` calls of the run. Left out when zero. |
| `files edited` | Distinct files changed by the main agent’s `edit` and `write` calls, including calls in scripts. Line counts cover replacements and new files, not a net diff. Overwrites show only the file count. |
| `in` | All input tokens of the run: uncached, cache reads, and cache writes. The share in parentheses is the part read from the cache. |
| `out` | The output tokens. When the provider reports reasoning tokens separately, they are shown as part of `out`. |
| Cost | Left out when the run reports no cost. |
| `requests` | The number of model requests, shown when there was more than one. |

The tokens and the cost are those of this run only. They include summary requests of automatic compaction and the subagents that finished during the run.

Queued messages share the run summary with the original prompt. Set `runSummary` to `false` to hide both lines.

## Resource budgets

These are development targets, not runtime limits. Run `./scripts/budget.sh` to measure them. The script needs `tmux` and uses a temporary config directory and a scripted Soma endpoint on localhost.

| Metric | Budget |
|---|---|
| Binary size | 15 MiB |
| Time to first prompt, mean of 50 runs | 10 ms |
| Memory 30 seconds after a reply on a resumed session | 30 MiB |
| Memory after subagents and compaction | 30 MiB |
| Memory after a codemode script | 30 MiB |
| CPU time over 60 idle seconds | 0.05 s |

The script measures physical footprint on macOS and resident size on Linux. For historical measurements, see the [Starlark benchmark archive](research/starlark-codemode-spike/final/README.md).
