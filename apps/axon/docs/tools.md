# Tools

Callosum provides the agent's tools: see [local tools](../../../docs/cli.md#local-tools). This page covers Axon's own web commands and how tool calls appear on screen.

## Web commands

`axon search` and `axon fetch` work without a session. Callosum doesn't tell the agent about them. To let it use them, say so in your prompt or in the project's `AGENTS.md`.

### Search the web

Run `axon search "query"` to search DuckDuckGo. Quote each query separately. Use `--limit` to change the number of results per query (default 8, maximum 20).

### Fetch page content

Run `axon fetch URL...` to fetch up to 10 pages as Markdown. A call shares a limit of 2,000 lines and 50 KiB between its pages. To continue a truncated page, repeat the command with the `--offset` from its footer.

A direct fetch understands GitHub repository, file, issue and pull request URLs, and uses `GITHUB_TOKEN` for GitHub when set. It doesn't read PDFs.

With `--render`, every URL goes through Cloudflare Kitesurf, which runs the page's JavaScript:

```sh
axon fetch --render https://example.com
```

Both [Kitesurf variables](configuration.md#rendered-fetches) must be set. Cloudflare receives the URL. Rendering has a 30-second deadline, never falls back to a direct fetch, and isn't guaranteed to reach `localhost` or private addresses. Repeat `--render` when you continue a page.

Both commands exit with status 1 if some queries or pages failed and 2 for invalid arguments.

## Tool calls on screen

Each row starts with `▸`: dim while running, green on success and red on failure. Some of Callosum's tools appear under Axon's names: `shell` as Bash, `list` as List, `grep` as Search, `edit` as Update and `code` as Script.

The quiet view, the default, collapses finished calls into one row:

```
▸ 4 reads · 2 searches · 3.1s
```

The row counts calls by kind and ends with the time they spanned. Loaded history leaves out the time. Two kinds of call keep their own row:

- A successful edit or write, where it happened. It names the file, without a diff.
- A failed call, unless a later call resolves it: the same tool with identical arguments succeeds, or an edit or write of the same file succeeds.

Press Ctrl+O for the detailed view, which shows each call in order. Calls made by a script appear indented under it. Slow calls show their duration.

Click a row to read its saved result. A collapsed row opens its first call. Images in results aren't shown. Output that Callosum shortened says so.

## Working indicator

During a run, the indicator shows the current activity and elapsed time. At an idle prompt, nothing runs.

## Run summary

The quiet view ends a run with one line when there is more to say than the time:

```
✓ 1 file edited · 8.4s
```

The detailed view shows the parts that are known:

```
✓ 1m 23s · 14 tools (9 reads) · 3 scripts · 2 files edited · 48.2k in (87% cached) · 2.1k out · $0.042
```

| Part | Meaning |
|---|---|
| Marker | `✓` for a normal end, `■ interrupted` after a cancel, `✗ failed` after an error. |
| Time | From the start of the run to its end. |
| `tools`, `reads`, `scripts` | The calls of the run, including calls made by scripts. `scripts` counts Code Mode calls. |
| `files edited` | Distinct files that Callosum reported as changed. Changes made by shell commands aren't counted. |
| `in`, `out` | The tokens that Callosum reported for the run. The share in parentheses came from the cache. |
| Cost | Soma's estimate. Left out when none was reported. |

Set `runSummary` to `false` to hide both lines.
