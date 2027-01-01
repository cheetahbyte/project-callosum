# Axon terminal parity checklist

**Verdict:** `axon --callosum` is good enough for text-only turns. It is not at parity with native Axon. Most remaining gaps are in the adapter: the SDK gained the needed calls in [#65](https://github.com/cheetahbyte/project-callosum/pull/65), but Axon still pins a version from before it. Four things need more than wiring: restored usage and cost, MCP connection state, `/compact`, and `/btw` while idle.

## Baseline

Checked on 2027-01-01. This replaces the earlier inventory of Callosum's own terminal, which is in this file's Git history.

| Side | Revision |
| --- | --- |
| Native and adapter | `../axon` at `145ffcb` **plus uncommitted changes** (read-only `/agents`, child progress). SHA-1 of `git diff` starts `5c2cd1557144`; the untracked `terminal_callosum_agents.go` is not in that hash |
| SDK | This repository at `7ac2b11` (#65), `client/` unmodified |
| SDK that Axon compiles | `52c3e0b43d8f`, without `client/terminal.go` ([go.mod](../../../axon/go.mod#L7)) |

An untracked `apps/axon/` appeared here during the audit. Its `cmd/axon` matched `../axon/cmd/axon` when compared. Axon links need the sibling checkout, and their line numbers refer to the working tree above.

**Status:** **Same** = same behavior. **Differs** = works, but not like native. **Missing** = unavailable through the adapter.
**SDK:** **Ready** = a public call covers it. **Partial** = covers some of it. **None** = no public call. **n/a** = terminal-only work.

## Footer

Target, from the reference screenshot. Values are examples:

```text
Astra 6.3 · low                                                        Run on: Local
~/Developer/active/project-callosum · 󰘬 main ?7     7.8k tokens · 0% of 872k · $0.122 · cache 36% · mcp 7/8
```

The screenshot is not Axon's default setup. It needs `"icons": "nerd"` and `"statusLine": ["cwd", "git", "context", "cost", "cache", "mcp"]`. The default omits `cache` and `mcp` ([interactive_view.go](../../../axon/cmd/axon/interactive_view.go#L81)). The icon is U+F062C ([source](../../../axon/cmd/axon/interactive_view.go#L72)). Use the same settings on both sides.

With those values, Axon's own footer code rendered this at 160 columns (padding shortened):

```text
native    ~/Developer/active/project-callosum · 󰘬 main ?7  …  7.8k tokens · 0% of 872k · $0.122 · cache 36% · mcp 7/8
callosum  /Users/<user>/Developer/active/project-callosum  …  est 0.122 · session cache 36%
```

| Field | Adapter today | SDK | To reach parity |
| --- | --- | --- | --- |
| [ ] Model `Astra 6.3` | **Differs.** Blank in a new session until the first run, unless `--model` is set ([state](../../../axon/cmd/axon/terminal_callosum.go#L104)) | Partial: `Models` lists models but names no default | Show the host's default before the first turn, or say that none is chosen |
| [ ] Effort `low`, accent color | **Differs.** Same renderer, but blank until set or reported by a run; resume restores only the model ([hello](../../../axon/cmd/axon/terminal_callosum.go#L119)) | None for a saved conversation's effort | Restore it, or leave it blank on purpose |
| [ ] `Run on: Local` | **Differs.** Shows `Callosum` ([remoteHint](../../../axon/cmd/axon/attach.go#L1268)) | n/a | Decide: keep the backend name, or `Run on: Local · Callosum` |
| [ ] Directory with `~` | **Differs.** Absolute path, because only `localHost` shortens it ([statusLine](../../../axon/cmd/axon/attach.go#L1305)) | n/a | Shorten it for Callosum too |
| [ ] Git icon, branch, `?7`, pull request | **Missing.** `refreshGit` returns early ([source](../../../axon/cmd/axon/attach.go#L1297)) | n/a | Allow it for a Callosum checkout, including refresh on focus and after runs |
| [ ] `7.8k tokens · 0% of 872k` | **Missing.** The adapter sets neither value | Ready: [`ContextUsage`](../../client/terminal.go#L159) and [`Model.Window`](../../client/models.go#L19) | Tokens = `LastRequest` input + cache read + cache write. **Do not use `Bytes` or `Limit`**: they are bytes. This is the last request's size, while native estimates the current context |
| [ ] `$0.122` | **Differs.** `est 0.122`, or `cost n/a` without a price ([source](../../../axon/cmd/axon/interactive_view.go#L161)) | Partial: [excludes subagents, and is absent for saved results](../go-client.md#usage-and-cost) | Keep `est` while the total is partial. Native includes subagents |
| [ ] `cache 36%` | **Differs.** `session cache 36%`, only for turns seen in this attachment ([docs](../../../axon/docs/callosum.md#input-during-a-run)) | Partial: same limits | Keep the label until the whole conversation can be totalled |
| [ ] `mcp 7/8` | **Missing.** Both counts are 0, so it is hidden ([source](../../../axon/cmd/axon/interactive_mcp.go#L19)) | Partial: [`MCPServers`](../../client/terminal.go#L267) lists names, `CheckMCPServer` tests one | Do not invent "connected". Show `mcp 8` for selected servers, or add a status call |

Also check these segments, which the idle screenshot cannot show:

- [ ] `elapsed`: **Same** while a run is active.
- [ ] `subagents`: **Differs.** Counts live children of the run being watched.
- [ ] `background`: **Missing.** SDK ready: [`Jobs`](../../client/terminal.go#L241).
- [ ] `ro`: **Missing.** SDK ready: [`StartRequest.ReadOnly`](../../internal/hosted/wire/wire.go#L43).
- [ ] `checks failing`: **Missing.** SDK: none.

**Footer checks**

- [ ] At 160 and 110 columns, the native fixture matches the second target row, apart from padding.
- [ ] At 80 columns, native drops `cache`, shortens context to `0%` and keeps cost and `mcp`. Callosum now keeps only the path and cost.
- [ ] Context turns yellow at 70% and red at 90% ([thresholds](../../../axon/cmd/axon/interactive_view.go#L74)).
- [ ] After detach and resume, each field is restored or marked unavailable. None shows a false zero.

## Keybindings

Native reference: [keyboard shortcuts](../../../axon/docs/interface.md#keyboard-shortcuts). Most gaps come from `localHost` being false for Callosum ([terminal.go](../../../axon/cmd/axon/terminal.go#L151)).

| Key | Adapter today | SDK | Check |
| --- | --- | --- | --- |
| [ ] Enter, idle | **Same** | Ready | One submit starts one run, also after a lost response |
| [ ] Enter, running | **Differs.** Steers with text only, up to 16 KiB, and cannot be recalled ([source](../../../axon/cmd/axon/terminal_callosum_steer.go#L32)) | Ready: `Steer` | Delivered once; undelivered text returns to the editor |
| [ ] Alt+Enter, running | **Differs.** Held only in this terminal ([source](../../../axon/cmd/axon/local_followups.go#L13)) | Ready: [`Enqueue`](../../client/terminal.go#L202) | Close the terminal mid-run: the follow-up still runs once |
| [ ] Alt+Up | **Differs.** Takes back local follow-ups, not sent corrections ([source](../../../axon/cmd/axon/hosted_queue.go#L71)) | Partial: `DiscardQueued` for follow-ups, none for steering | Text returns in order and does not run |
| [ ] Esc, Ctrl+C, running | **Same** | Ready: `Cancel` | Shows aborted only after the host confirms; waiting text returns |
| [ ] Ctrl+C twice, Ctrl+D | **Differs.** Leaves; the host keeps working | n/a | Says that the run continues |
| [x] **Ctrl+E with a draft** | Fixed in the [imported terminal](../../apps/axon/cmd/axon/attach.go). Multiline and attachment-only drafts survive. | n/a | With `abc` typed, Ctrl+E keeps the session open and the cursor moves to the end |
| [ ] Ctrl+E, empty and idle | **Differs.** Leaves instead of opening Run on | n/a | Decide, then make `?` match |
| [ ] Ctrl+G | **Missing.** Does nothing ([source](../../../axon/cmd/axon/attach.go#L854)) | n/a | Saved editor text returns unsent |
| [ ] `@` | **Missing.** No file menu ([source](../../../axon/cmd/axon/hosted_files.go#L38)) | n/a for files | `@att` offers `attach.go`. Hide Axon agent names, which Callosum does not know |
| [ ] `/` | **Differs.** Built-ins are reduced; skills work; no prompt templates ([source](../../../axon/cmd/axon/terminal_callosum.go#L135)) | n/a | Every listed command works |
| [ ] Ctrl+P | **Differs.** Cycles the whole catalog, not the scoped set ([source](../../../axon/cmd/axon/attach.go#L1080)) | Ready: `Models` | Cycles only the scoped models |
| [ ] Shift+Tab | **Differs.** Refused during a run ([source](../../../axon/cmd/axon/terminal_callosum_models.go#L42)) | Ready: `Effort` per start | The next start carries the shown effort |
| [ ] Ctrl+V | **Differs.** Attaches, then sending is refused | Partial | See [Attachments](#attachments) |
| [ ] Drag, double-click, triple-click | **Missing.** Selection is local-only ([source](../../../axon/cmd/axon/attach.go#L737)) | n/a | Selected text reaches the clipboard |
| [ ] Click on a tool call | **Missing.** "This session does not serve saved results" ([source](../../../axon/cmd/axon/interactive_result.go#L16)) | Ready with `Retain`: [`Operation`](../../client/terminal.go#L147) | Opens the full result, also after resume |
| [ ] Ctrl+O | **Differs.** Toggles, but tool arguments and output are reduced | Ready: `Detail`, `Retain` | Shows complete arguments and results |
| [ ] `?` | **Differs.** Lists keys that do not work here; only the `/agents` row adapts ([source](../../../axon/cmd/axon/interactive_view.go#L443)) | n/a | Each listed key does what it says |
| [ ] Editing keys, Up, Down, Ctrl+F, PgUp, PgDn, wheel | **Same** shared code ([editor](../../../axon/internal/tui/editor.go#L76), [scroll](../../../axon/cmd/axon/attach.go#L877)) | n/a | Existing native tests |

## Attachments

Native takes up to eight PNG, JPEG, GIF or WebP images by paste, drag or path ([docs](../../../axon/docs/interface.md#images)). The adapter shows the image marker, refuses to send and keeps the draft ([source](../../../axon/cmd/axon/attach.go#L1018)).

| Item | SDK | Check |
| --- | --- | --- |
| [ ] Send an image with a prompt | Ready: [`Attachments`](../../internal/hosted/wire/wire.go#L47) takes absolute file paths | The model receives the image; a failed start keeps text and image |
| [ ] Send a clipboard image | Partial: the adapter must first write the bytes to a file | The file is private, and removed once the host has its copy |
| [ ] Queue an image | Ready: [`QueueSettings.Attachments`](../../client/terminal.go#L100), but the host stores only the path and [reads the file when the turn starts](../../internal/runtime/queue.go#L196) | The file survives until that turn starts, also after the terminal closes |
| [ ] Steer with an image | None: [`SteerRequest`](../../internal/hosted/wire/wire.go#L66) is text only | The draft returns with its image and a clear reason |
| [ ] Refuse a model without image input | Ready: [`Model.Images`](../../client/models.go#L20) | Refused before sending; draft kept |
| [ ] Limits | Host: [10 files, 20 MB each, images up to 5 MB](../../internal/attachment/attachment.go#L20). Axon: [8 images](../../../axon/internal/attach/image.go#L20) | Eight images work; an image over 5 MB is explained, because the model would not see it directly |
| [ ] Show markers after resume | None: the host's [turn view](../../internal/runtime/clientread.go#L46) has attachments, but the SDK's [`DetailedTurn`](../../client/terminal.go#L14) drops them | `[Image #1]` reappears |

## Session controls

Native offers every optional capability ([terminal_axon.go](../../../axon/cmd/axon/terminal_axon.go#L28)). The adapter offers models, effort, steering and a read-only agent list.

| Control | Adapter today | SDK | Notes and check |
| --- | --- | --- | --- |
| [ ] `-c`, `--resume ID` | **Same** for full IDs and the latest | Ready | Rejoins a live run without repeating output |
| [ ] `/new` | **Missing** ([gate](../../../axon/cmd/axon/interactive_commands.go#L70)) | Ready: start without a conversation ID | [`switchSession`](../../../axon/cmd/axon/hosted_sessions.go#L28) drops the `callosum` flag; fix that first |
| [ ] `/resume` | **Missing** | Ready: [`ListConversations`](../../client/history.go#L76) | Picker shows title and time, including past the first page |
| [ ] `/restart` | **Missing** | n/a | Reopens with `--callosum` and the same conversation |
| [ ] `/detach`, `/quit` | **Differs.** Both leave, and print no resume command | n/a | Prints `axon --callosum --resume ID`; the run continues |
| [ ] `/model`, `/effort` | **Differs.** Work between turns; no context size in the picker | Ready | The next start carries both values |
| [ ] `/scoped` | **Missing** | n/a: can be stored locally | See Ctrl+P |
| [ ] `/ro` | **Missing** | Partial: per start, not during a run | Stricter than native: [no shell, MCP or delegation](../go-client.md#tool-content), while [native still allows `bash`](../../../axon/docs/extending.md#read-only-mode) |
| [ ] `/context` | **Missing** | Partial: categories in bytes, last request in tokens | Never label bytes as tokens |
| [ ] `/compact` | **Missing** | None | [Open](../specs/0007-hosting-and-connectivity.md#terminal-parity). Keep it hidden |
| [ ] `/handoff` | **Missing** | Partial: `HandoffRecord` and `HandoffOf` | The record is deterministic, so `/handoff INSTRUCTIONS` has no equivalent |
| [ ] `/btw` | **Missing** | Partial: `AskDuring`, only during a run | Side answer stays out of the conversation |
| [ ] `/cd` | **Missing** | None | [Open](../specs/0007-hosting-and-connectivity.md#terminal-parity). Keep it hidden |
| [ ] `/tasks` | **Missing** | Ready: `Background`, `Jobs`, `JobOutput`, `StopJob` | List, read and stop one command |
| [ ] `/agents` | **Differs.** Labels like `Child 1`; no stop, model or tokens ([source](../../../axon/cmd/axon/terminal_callosum_agents.go#L179)) | Ready: [`Subagents`, `StopSubagent`](../../client/terminal.go#L177) | Ctrl+X stops one child; the parent continues |
| [ ] `/mcp` | **Missing** | Partial: list, test and select; no login, reconnect or live state | A start names exactly the selected servers |
| [ ] Questions | **Missing.** The adapter never sets `Questions` | Partial: [one answer](../../client/questions.go#L33); no multi-select, steps or going back | Answer once; cancelling closes the panel |

## Transcript

- [ ] **Reasoning: Missing.** The adapter ignores `EventReasoning`. SDK ready with `Detail`.
- [ ] **Live tool detail: Differs.** It shows redacted previews. `Detail` adds unredacted arguments and results, which may hold secrets.
- [ ] **Saved history: Differs.** It loads the whole conversation and shows tool counts only ([source](../../../axon/cmd/axon/terminal_callosum_history.go#L26)). SDK ready: [`Turns`](../../client/terminal.go#L131) pages backwards with calls and results. Only runs started with `Retain` have them.
- [ ] **Diffs after edits: Differs.** Only the path arrives, with line counts unknown ([source](../../../axon/cmd/axon/terminal_callosum_events.go#L197)).

## Suggested order

1. **Draft protection verified:** `cd apps/axon && go test ./cmd/axon -run CtrlE -count=1`.
2. **Enable local features:** separate "the checkout is local" from "Axon owns the runtime". That split covers `~`, Git, Ctrl+G, `@`, selection, `/new`, `/resume` and `/restart`. Setting `localHost` to true would also enable code that assumes an Axon runtime.
3. **Update the SDK pin, and the `callosum` on `PATH`.** An older host refuses the new calls.
4. **Add context, history and results**, after deciding whether `Retain` and `Detail` are on by default.
5. **Move follow-ups to the host queue**, then add images, `/tasks` and agent stop.

**Design question for step 5:** the host can start a queued turn, or a turn after a background command, without telling the terminal. The SDK has no push for this; it says to [watch `Queue` or `ActiveRuns`](../go-client.md#background-commands). Axon [forbids polling while idle](../../../axon/AGENTS.md). Add a conversation event stream, or agree on an exception.

## Evidence and limits

- **Passed:** focused Axon tests for the adapter, core capabilities and terminal conversation.
- **Passed:** the Axon tests named `Callosum`, unmodified, built against this checkout's SDK through a temporary workspace file. Updating the pin does not break them.
- **Passed:** focused Callosum tests for saved work, read-only turns, queue, subagent stop, jobs, MCP selection and background commands ([terminal](../../internal/hosted/public_terminal_test.go), [background](../../internal/hosted/public_background_test.go)).
- **Rendered:** both footers, at 160, 110 and 80 columns, with a temporary test overlay. Nothing was written to Axon.
- **Not tested:** a live model, a real terminal session, the clipboard, the installed `callosum` version, or the race and full suites. Keybinding results come from source, not key presses.

To repeat the adapter tests from `../axon`:

```sh
go test ./cmd/axon -run 'Callosum|CoreSession|TerminalConversation|StateRefreshWorks' -count=1
```
