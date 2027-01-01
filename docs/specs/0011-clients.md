# 0011 — Desktop and mobile clients

> Historical client specification. This repository now ships the headless runtime, its APIs and a new [web interface](0007-hosting-and-connectivity.md#web-interface). The earlier desktop, phone, web and messaging interfaces have been removed.

Native desktop ADE, inbox, daily desktop, project agents, assistants page, Mermaid, provider usage, skill invocation, subagents, menu bar assistant, live activity, MyGo desktop, iPhone app, desktop navigation, and Today view.

## Contents

- [Native desktop ADE (0022)](#native-desktop-ade-0022)
- [ADE inbox (0039)](#ade-inbox-0039)
- [Start a work day on macOS (0043)](#start-a-work-day-on-macos-0043)
- [Desktop project agents (0049)](#desktop-project-agents-0049)
- [Desktop Assistants page (0052)](#desktop-assistants-page-0052)
- [Mermaid rendering (0060)](#mermaid-rendering-0060)
- [Provider usage (0065)](#provider-usage-0065)
- [Desktop skill invocation (0066)](#desktop-skill-invocation-0066)
- [Desktop subagents (0067)](#desktop-subagents-0067)
- [Menu bar assistant (0068)](#menu-bar-assistant-0068)
- [Live reply activity (0076)](#live-reply-activity-0076)
- [MyGo desktop (0087)](#mygo-desktop-0087)
- [iPhone app (0088)](#iphone-app-0088)
- [Desktop navigation (0089)](#desktop-navigation-0089)
- [Today view (0092)](#today-view-0092)
- [Proposed · Review and continue work across runtimes](#proposed--review-and-continue-work-across-runtimes)

---

## Native desktop ADE (0022)

**Status:** Proposed; implemented and verified headlessly against the real command and helper (`scripts/desktop-e2e.py`) and against a real host (`scripts/desktop-hosted-e2e.py`), not yet seen on screen ([plan](../plans/2026-12-20-ade.md), [#19](https://github.com/cheetahbyte/project-callosum/issues/19)) · **Milestone:** M8

On a Mac, pick a project and one of its checkouts, review what changed there, trace a changed file to the run and conversation responsible, read that conversation, and send an explicit follow-up or start a new conversation, each running in exactly that checkout. See the [roadmap](../roadmap.md), [Git worktrees](../adr/0007-git-worktrees.md), [conversations](0004-storage-and-context.md#durable-conversations-0007), [work history](0004-storage-and-context.md#connected-work-history-0008), [continuation](0004-storage-and-context.md#continue-a-conversation-0009) and [recovery](0001-execution-and-recovery.md#recovery-0010).

The desktop app is a client of the local `callosum` command. It owns presentation and selection only. Storage, recovery, authority, context rebuilding and inference stay in the command; the app never opens the database.

### Contract

- **Native and separate.** A SwiftUI macOS app built with SwiftPM in `apps/desktop-old`, with no third-party packages. `swift build` and `swift test` work offline. `swift run CallosumDesktop` starts it.
- **Project and checkout.** The sidebar shows project folders and main chats, not a row per worktree. Selecting a project chooses its own usable checkout when available. Opening an existing thread selects its exact checkout. The checkout menu and explicit creation remain accessible in the toolbar. See [0046](0010-projects-and-sessions.md#conversation-first-projects-0046).
- **Typed reads.** The app reads saved work with `callosum read threads`, `read conversations`, `read conversation ID`, `read run RUN_ID`, `read changes PATH` and `read timeline`. Each prints one JSON object with `version: 1` and exits 0, or prints a message on stderr, nothing on stdout, and exits non-zero. None contacts a model or needs credentials. The views are the runtime's (`internal/runtime/clientread.go`: `ReadConversations`, `ReadConversation`, `ReadRun`, `ReadChanges`, and `ReadTimeline` in `clientread_timeline.go`), built from the same records as `resume` and `history`; the command only encodes them. They hold no tool arguments, tool results or file contents. The app ignores unknown fields, and reports a different version or malformed output as such, without crashing.
- **Conversations.** An empty list is an empty state, not an error. A turn has its run ID, prompt, steering, outcome and answer, newlines included. For dedicated project chats and initial project assignments, display the message or task without runtime instructions or assistant memory. The original prompt remains in runtime history.
- **Activity.** A run shows whether it was an agent run (`tools`), requests with missing usage distinct from zero, operations, changes, derived call states, outcome and recovery decision; records carry `seq` for their order. A run recorded before [ADR 0011](../adr/0011-trusted-agents.md) may carry a `legacy_grant`, shown as history only. A changed file lists the runs that changed it. The Activity list is the checkout's saved runs across all its conversations, newest first, from `read timeline` (the runtime's store, at most 200 runs, with `truncated` set when older ones exist), so it is the same in a new session. Each row names its run, conversation (a link that opens it), status, a live flag, the number of confirmed changes with up to five paths, and operations whose effect is unknown; it holds no prompts, answers or file contents. A run in a newer record format reads `unreadable` without hiding the rest. Selecting a row opens the run; a run ID can still be entered. Unknown effects, live runs and incomplete records are shown as such, never as failure or success.
- **Review.** The app runs `callosum-review --cwd PATH` and reads one JSON object from stdout: `{root: string, head: string, branch: string, files: [{path: string, status: string, diff: string, truncated: bool}]}`. The helper is owned by a separate change (`cmd/callosum-review`). A missing helper, a non-zero exit, or output that is not this shape leaves the rest of the app usable and explains what is missing. Unknown extra fields are ignored. A truncated diff is labelled. Selecting a file offers the runs that changed it.
- **Explicit continuation.** The Send button or Return in the composer immediately submits the draft to the displayed checkout and conversation. Shift-Return inserts a newline. No sheet is shown. The agent has file editing and native shell without approval prompts ([ADR 0011](../adr/0011-trusted-agents.md)). It runs exactly `callosum resume ID "follow-up"`; there is no access choice and no tool flag. The answer streams from stdout; `run=`, `state=`, `request=` and recovery lines from stderr appear as progress. The user can stop the process (SIGINT, so the command records cancellation). The prompt is passed as one argument after `resume ID`, never through a shell. The command stops parsing flags at `resume`, so text beginning with `-` stays a prompt; no `--` is inserted, because before `resume` it would turn `resume` into the prompt.
- **New conversation.** From the conversations list, including an empty one, the user opens a composer for the selected checkout. The first message runs directly as `callosum -- "text"` in that checkout: `--` makes the text the prompt whatever it says, and no other flag is added. It streams and stops like a follow-up, and shares its one-at-a-time limit. The new conversation's ID comes from the command's `conversation=ID run=ID` line; after exit the app opens it only if the reloaded list shows it saved, the same checkout is selected and the composer is still shown. Text typed during the run carries over. A start refused or stopped before a run was accepted returns its text to the composer.
- **Hosted work.** When the selected checkout's host answers `callosum host bridge` (one JSON request on stdin, NDJSON lines on stdout told apart by their keys, exit 1 after an error line; see [0016](0007-hosting-and-connectivity.md#local-hosted-connectivity-0016)), a message runs there (`start`, with the conversation ID for a follow-up) instead of as a child; without a host it runs locally as above. The Host Status command shows the mode; hosted work outlives the window and the app. The app follows each run with `observe` by cursor, follows again after a broken stream (up to five times in a row, then on request), and lets a snapshot replace the text. On selecting a checkout it asks `status` and `list` and follows the host's active runs, so work started earlier, in another checkout or before a restart of the app, can be found again; a failed `list` after a successful `status` keeps the checkout hosted and shows that its active runs were not listed, until a later listing succeeds. Stop (`cancel`) and steering (`steer`, from the composer while that conversation's run is active) happen only when asked. A start or steering message that may have reached the host (the bridge's `uncertain`, a timeout, or an exit without a line) is shown as unconfirmed and resent only when the user asks, with the same request ID. The bridge's `disconnected` while observing is followed again from the last cursor. A refusal returns the text to its composer; `conversation_busy` offers the active run for steering. Nothing falls back to a local run. Closing the window or quitting the app stops only the following (`detachHostedRuns`), never a hosted run. The app never interprets the bridge's stderr. Runs in several checkouts proceed at once.
- **New checkout.** The sidebar's New Checkout button runs `callosum workspace create` in the selected checkout and reads one JSON object with `version: 1`, `path`, `base` and `source`. Once created, the app lists the checkouts again and, if the source is still selected, selects the new one with a new conversation. A refusal shows the command's message and changes nothing. See [parallel checkouts](0008-computers-and-workspaces.md#parallel-checkouts-0035).
- **Workspace.** One window: a sidebar of projects, the selected project's checkouts and the selected checkout's conversations grouped by day; the conversation with its composer in the middle; review and activity in an inspector the user shows or hides. A file or run opens in place of the conversation and Back returns to the conversation it came from. Every composer (conversation or new, per checkout) keeps its draft in memory while the user switches; text of a follow-up or start refused before acceptance returns to its own composer. The user can reach conversations, the inspector, Back and the composer from the keyboard.
- **Binaries.** The app finds `callosum` and `callosum-review` from, in order: a path set in the app, `CALLOSUM_BIN` / `CALLOSUM_REVIEW_BIN`, a sibling of the other binary, then `PATH`. A missing `callosum` is reported with how to fix it.
- **Privacy.** The app stores only chosen directory and binary paths; drafts, titles and run IDs stay in memory. It logs no prompts, answers, diffs or environment. It passes its own environment to children unchanged and never reads or shows credentials.

### Failure and cancellation

A child that exits non-zero shows its bounded stderr and exit status. A child that cannot start names the path. A follow-up that fails before a run is accepted (missing `SOMA_*`, oversize context, wrong workspace) changes nothing and shows the command's message. Stopping a follow-up interrupts the child; the app then reloads the conversation rather than assuming an outcome. Read-only commands have a timeout; a follow-up does not, beyond the command's own.

### Acceptance cases

Unit tests use executable fixture scripts in a temporary directory in place of both binaries. No model calls, no real data directory, no network.

- [x] **Listing and showing.** Fixture JSON for `read conversations` and `read conversation ID` decodes into conversations and turns; a prompt and answer containing lines that start with `user: ` or `assistant [` round-trip exactly. The fixture records that it ran in the selected checkout.
- [x] **Run inspection.** Fixture JSON for `read run` and `read changes` decodes into a run with missing usage kept distinct from zero, unknown effects, a recovery decision, a legacy grant or none, and an incomplete record. A different version and malformed JSON each produce a distinct, non-fatal error.
- [x] **Runtime views.** `go test ./internal/runtime -run TestClientRead` builds every view from a real saved run without a command, and refuses unknown IDs and outside paths; `cmd/callosum` tests the encoded output, exit codes and usage errors.
- [x] **Timeline.** `go test ./internal/runtime -run TestClientReadTimeline` builds the view from real saved runs of several conversations, a run that died and a live one, and keeps another workspace out; `internal/history` tests its bound and a newer-format run; `cmd/callosum` tests the encoded `read timeline`. Swift tests decode it, show a failure without breaking conversations, and list runs of a new session and a follow-up from the command's history. `scripts/desktop-e2e.py` checks the timeline of the real worktree and main checkout.
- [x] **Review.** Valid helper JSON decodes. A missing helper, a failing helper and malformed JSON each produce a distinct, non-fatal state.
- [x] **Continuation.** Send starts `resume ID "text"` and never a tool flag; text beginning with `-` is still treated as a prompt; stdout streams in order; stderr yields the run ID and states; stopping interrupts the child. Editing alone launches nothing.
- [x] **New conversation.** Send starts `-- "text"` (also for `resume` or `-v`) in the selected checkout, exactly once; the answer streams while the composer is shown; the saved conversation opens after exit. A refused start, or one stopped before acceptance, returns the text; one stopped after acceptance opens the conversation; switching checkouts during a start keeps it, its run and its result in the original checkout.
- [x] **Workspace.** Each composer keeps its own draft across conversations and checkouts; a file or run returns to the conversation it was opened from with its draft, and a checkout change forgets that target; previous and next follow the sidebar's newest-first order and stop at the ends; conversations group by day; refused text returns to its own composer after the user moved on.
- [x] **Hosted work (fixture bridge).** `HostBridgeTests` and `HostedModelTests` drive a scripted `host bridge` gated by files: exact requests and working directory, refusal codes, timeouts and silent exits as uncertain, protocol violations, frames until the outcome, detach without cancel; a hosted start and follow-up stream and reload; an uncertain start or steering message is resent only on request with the same request ID; an unavailable host gives the text back without a local run; `conversation_busy` finds the run to steer; a broken stream resumes from its cursor and a snapshot replaces the text; following is lost after repeated failures and resumed on request; a failed list after status is shown and cleared by the next listing; stop asks the host; two checkouts run at once; a new session finds and follows active runs; quitting stops no hosted run.
- [x] **Hosted work (real host).** `scripts/desktop-hosted-e2e.py` serves a durable host in a temporary checkout with a loopback provider gated by files and drives `AppModel` through the real `callosum host bridge` (`HostedEndToEndTests`): a start runs in the host while its model request waits; the app stops following as on quit and the host still lists the run; resending the start's request ID is a duplicate of the same run; a new app session finds and follows the run and sees it complete with the exact answer; the conversation continues in the host as its second turn; a third run is stopped from the app and ends `cancelled`. The provider saw exactly three requests, and the saved conversation has turns `completed`, `completed`, `cancelled`. `scripts/desktop-e2e.py` still passes: without a served host the bridge answers `unavailable` and the app runs locally.
- [x] **Hosted work in parallel checkouts (real hosts).** `scripts/desktop-parallel-e2e.py` drives `AppModel` (`ParallelHostedEndToEndTests`): it creates two checkouts of a temporary project, a durable host serves each, and a start in each checkout runs in that checkout's host while both model requests wait at the provider. After the app stops following, each host lists only its own run; a new app session finds and follows each run only in its checkout, and ending one leaves the other active. Each created checkout saved exactly its conversation, the project none, and the project's files and branches are unchanged.
- [x] **Checkouts.** `git worktree list --porcelain` output parses; a non-repository directory yields itself.
- [x] **End to end.** `scripts/desktop-e2e.py` with built binaries saves a conversation in a linked worktree of a temporary Git project through a loopback provider, then drives `AppModel` headlessly: both checkouts listed, the main checkout without conversations and with only its own change, the worktree's staged, unstaged, deleted and untracked files, the exact transcript, a changed file traced to its run, a follow-up whose effect lands only in that worktree, recorded as the conversation's second turn, and a new conversation started in the empty main checkout whose prompt begins with `resume`, whose effect lands only there, and which the app opens once saved.
- [x] **New checkout.** See [spec 0035](0008-computers-and-workspaces.md#parallel-checkouts-0035), acceptance 6 to 8; the end-to-end run also creates a checkout of the main one and starts a second assignment there.
- [x] **Go checks.** The Go build, tests, race tests, vet and lint pass.
- [ ] **On screen.** Multi-line transcripts, a missing helper, dark mode and keyboard navigation seen in the running app. Not done: no UI was launched.

### Non-goals

`--retain-context` and other work flags (also for a new conversation), approvals, live observation of a run started elsewhere other than the host's active runs, editing files, staging or committing, removing worktrees (creating one is [spec 0035](0008-computers-and-workspaces.md#parallel-checkouts-0035)), starting or supervising a host, multiple windows, signing, notarization and distribution. A machine-readable stream of follow-up progress (decision 2).

### Decisions

1. **SwiftUI over a web shell.** The roadmap asks for a native desktop; SwiftPM keeps it buildable without installs. The UI is a thin layer over a UI-free library, so it can be replaced.
2. **Typed reads through the runtime.** Saved work is read through `callosum read`, whose views the runtime defines, instead of parsing `resume` and `history` text, which split turns containing label-like lines. A CLI client keeps the app process-isolated and lets it use the installed command without linking Go; the views stay in the runtime so a future in-process or hosted client reuses them. Follow-up progress is still read from stderr lines while the command streams; unrecognized lines stay visible.
3. **Run IDs come from the runtime's history.** The timeline lists them from the store through the runtime, not from what a session has seen; the app learns other IDs from turns, a changed file or the user. It never reads the database.
4. **Review boundary** as stated under Contract, agreed with the `callosum-review` change.

---

## ADE inbox (0039)

**Status:** Proposed · M7/M8 · #18, #19

Open an inbox for the selected checkout, see the latest recorded trigger of each responsibility across assistants, and open the exact linked conversation without another model call. Use the existing [inbox](0009-assistants.md#recurring-responsibilities-0038) semantics; no scheduler dependency. No unread marker, background polling, new assistant or automatic execution.

`callosum read inbox` returns JSON `{"version":1,"items":[]}`. Each item has string fields `assistant_id`, `assistant_name`, `responsibility_id`, `trigger_id`, `triggered` (UTC RFC3339), `run_id`, `conversation_id`, `outcome`, and boolean `live`. Unaccepted items have empty run and conversation IDs, outcome `not_accepted`. Keep runtime ordering. No prompts, memory or tool content. Errors leave stdout empty.

Test empty, unaccepted and completed results, checkout switches during reads, a missing conversation, and preservation of drafts. The user can refresh explicitly. A stale response never navigates a different checkout. A fresh client can find the same run offline after restart.

---

## Start a work day on macOS (0043)

Proposed M6/M8 · #9, #19. At d02335f the desktop needs three separate binaries and inherited environment; the user's Fish function only sets Soma variables inside a single process. Goal: one command to build and launch locally. No global installation, GUI launch during tests, hidden host, live inference, startup listener or credentials copied to disk. Integration tests may use an isolated loopback provider.

`scripts/build-desktop.sh` builds a self-contained macOS app under `apps/desktop-old/.build/Callosum.app`, with CallosumDesktop, callosum, callosum-review in Contents/MacOS. A Finder launch must discover these without PATH changes. Explicit helper configuration still wins. Do not overwrite unrelated output. The build requires the macOS 27 SDK and targets macOS 27.0. `fish scripts/desktop.fish` rebuilds the bundle and launches the executable directly with inherited settings, never launching a previous bundle after a build failure; explicit `--axon` reads a local connection only when requested, validates URL and token, leaves upstream and model selection to the user and passes credentials only in the child environment. Never print secrets. Test with synthetic HOME and receiver only.

`callosum read readiness` is an offline, versioned runtime read for this checkout, not a ping. Exact JSON keys: `version` (1), `configured` (bool), `missing` (array of strings; only SOMA_URL, SOMA_TOKEN, SOMA_UPSTREAM, SOMA_MODEL), `model` (string, empty if unknown), `upstream` (string, empty if unknown). Use runtime config precedence. No paths, endpoint, credential or raw config errors. Never open a database or start inference. Settings make explicit that configured does not mean reachable. An open project agent chat uses its own checkout in Settings; otherwise Settings uses the selected checkout. If neither is available, nothing is read. Don't block offline inspection or editing drafts.

Keyboard users can focus the composer and start a fresh conversation in their current checkout without losing another thread draft. Existing send and stop semantics stay intact. Validate through focused model tests; actual macOS visual and accessibility checks remain separate.

---

## Desktop project agents (0049)

**Status:** Accepted · **Milestone:** M8 · Follow-up to [#18](https://github.com/cheetahbyte/project-callosum/issues/18) and [#19](https://github.com/cheetahbyte/project-callosum/issues/19)

Show a read-only **Project Agents** section above **Projects** for the selected project directory. Each header collapses independently without changing the selected chat or checkout. Load on selection and on expanding Project Agents again. Show empty, loading and unavailable states separately. Setup, takeover, sending as an agent and automatic host startup are out of scope.

`callosum read project-agents` in the selected directory returns version 1 JSON with `agents` entries containing `id` and `name`. It lists only current members of the explicitly attached project, not all assistants or work history. An unattached directory returns an empty list. No model or host is required. Proof: runtime membership tests and desktop helper tests for command scope and decoding.

---

## Desktop Assistants page (0052)

**Status:** Accepted · **Milestone:** M8 · Follow-up to #19

The sidebar opens a dedicated Assistants page, with a list of assistants and sections for model defaults, memory, and responsibilities. Listing, creating, and adding assistant memory work without a project selected. Assigning and triggering responsibilities still require a checkout; opening the page never starts work.

The desktop stores project-chat model defaults by stable assistant ID, with no credentials. These are local preferences, not runtime profile settings: they affect future sends and assignments in this app's project-agent chats. Only the Assistants page can change or reset this preference. Assistant chat composers have no model picker. A refused draft remains editable and links to the assistant settings. Regular conversations retain their composer picker.

The page extends the existing assistant client and commands rather than duplicating membership, memory, or responsibility rules in Swift. Test persistence, checkout scoping, updates in open chats, and that editing preferences does not start a run.

---

## Mermaid rendering (0060)

**Status: Accepted** — #19. The requested Diagram / Code switch extends the desktop Markdown view at `f775b83`.

Render closed Mermaid fences locally by default. Copy the displayed diagram as a full-resolution PNG in Diagram mode. Disable Copy while rendering. In Code mode or when rendering fails, copy the original text. Stream incomplete fences as code. Keep code visible if rendering fails. Switching sources must discard stale results. The stored answer does not change. Code with a known language is colored locally; copying code preserves the original text.

Plain code alone cannot preview diagrams. Use [BeautifulMermaid 1.0.4](https://github.com/lukilabs/beautiful-mermaid-swift/tree/1.0.4) in the desktop UI rather than shipping a web view or sending transcript data to an external renderer. Support is limited to the library’s diagram types.

Check a flowchart in light and dark appearance, copy the preview as an image, then switch to Code and compare the copied text with the original. Test incomplete, unsupported and non-Mermaid fences without inference.

Verified in a desktop preview with the supplied architecture flowchart in light and dark mode and switched to selectable source. Markdown tests cover original line endings, incomplete fences, local rendering and invalid syntax.

---

## Provider usage (0065)

**Status: Accepted** · M8 · 2026-12-21. Proposed for the smallest read-only sidebar slice; the user explicitly approved the presentation, Go/Swift boundary and local/host routing. See [verification](#verification) for results and limits.

### Behavior

- Pin one compact row per reporting provider (`api`) in the native sidebar footer, immediately above Settings and outside the scrolling assistant/project list. Label known providers **Claude** and **Codex**, using the official Claude Spark and OpenAI Blossom as monochrome marks in the native semantic secondary color. Use a readable label and generic gauge for an unfamiliar API. Use flexible, rounded 4 pt-high meters that fill the available width, with aligned tracks and a right-aligned column of tabular percentages. Use neutral fill below 75% and amber at or above 75%, based on the unrounded value. No heading, card, extra glass, placeholder or hardcoded provider rows.
- Show the highest actual percentage among the provider’s fresh windows, not a sum, average or assumed window. Break equal percentages by name for stability. Tooltip and VoiceOver identify the selected window and its duration and include every fresh reported window with its duration and percentage. Use `windowMinutes` for duration, not `primary` or `secondary`. Keep model-specific labels distinct (e.g. weekly Opus and weekly Sonnet).
- Fetch asynchronously when the main sidebar becomes active with a configured helper, then roughly every five minutes while active; no overlapping reads. Reevaluate on route changes, cancel on disappearance or route change and ignore late results from an obsolete route. Expire readings on the local clock at the earlier of `observedAt + 900` and `resetsAt`, including during an in-flight refresh. Still-fresh rows may remain visible during a same-route refresh; an empty or failed result removes them. Initial loading, unavailable routes and failures have no row or error banner. An actual reported 0% is valid; absence is not zero.
- Use the selected usable checkout’s durable host when detected, through its local socket and with that host’s settings. Otherwise use the configured local helper in a neutral directory, so local usage uses user and environment settings from launch and does not change with local navigation. Project settings cannot select a provider endpoint or credential. A failed hosted lookup never falls back to local. Neither route requires a selected upstream or model, starts a turn, or persists usage in Callosum.

### Version 1 contract

`callosum usage --json` writes one result to stdout. The socket host bridge accepts `{"version":1,"op":"usage"}` and returns `{"version":1,"usage":<result>}` (the bridge identifies success by its operation field); bridge-level refusals retain the existing bridge error envelope. Both routes use the same result:

```json
{"version":1,"windows":[{"api":"codex","name":"primary","usedPercent":78.5,"windowMinutes":300,"observedAt":1797850000,"resetsAt":1797853600}]}
```

`windows` is always an array, keyed by `(api, name)` without duplicates. `usedPercent` is a finite number in 0–100 inclusive; `windowMinutes` is a positive integer; timestamps are integer Unix seconds. A successful empty result has `windows: []` and no `error`. A failed lookup has `windows: []` and a sanitized `error` string; omit `error` on success. A malformed reply is a failed lookup; expired readings are simply omitted. CLI exit zero means the result was emitted, not that usage is available. Invalid invocation or inability to emit a result is nonzero. No credentials, account identifiers, endpoint URLs or raw upstream diagnostics may appear in output or logs.

### Evidence and design choice

- **Observed:** [Soma main at `bd4a3f74`](https://github.com/cheetahbyte/soma/commit/bd4a3f74fbe08d663b3d63afa49c5a769abb01c3) serves authenticated `GET /v1/limits` with `Soma-Protocol: 2` and a bearer credential. Its [limits handler](https://github.com/cheetahbyte/soma/blob/bd4a3f74fbe08d663b3d63afa49c5a769abb01c3/pkg/server/limits.go) returns `{"limits":[...]}` with fresh windows per `(api, name)` and drops them at 15 minutes or reset. The revision adds the idle Codex `/wham/usage` probe at most every five minutes per account; supported isolated Claude Code accounts can also be probed. Absence can be a normal result. The currently pinned [Soma module `d96eef20e169`](https://github.com/cheetahbyte/soma/tree/d96eef20e169/pkg) has protocol v2 wire constants, but no client `Limits` method. The module pin does not tell us what server is deployed; without the new server behavior, idle Codex readings are not assured.
- **Keep the current interface:** no sidebar request or result; consult provider tooling separately. This avoids another read and deployment dependency, but the model catalog can’t tell the user how close they are to a limit.
- **Fetch in Swift:** `loadLimits(endpoint, token)` could render on success and hide on failure. It would make Swift learn Soma auth, protocol, expiry and host credential routing, or would require exporting credentials. A change to protocol or host configuration would affect both languages.
- **Return rows from Go:** `usage()` could return ready-made rows (or `[]` on failure). This simplifies the immediate view but makes Go own desktop duration labels, accessibility copy and window selection; changing the presentation would change the shared backend contract.
- **Accepted:** `usage()` returns domain windows or a safe failure. Go owns configuration, authentication and wire normalization; Swift owns lifecycle, selection and native presentation. The extra versioned seam costs one contract test per language but keeps Soma changes in Go and presentation changes in Swift. This follows [model discovery](0002-configuration-and-models.md#model-discovery-0045), [deployment parity](../adr/0001-deployment-parity.md), and the [runtime ownership guide](../engineering.md#runtime-ownership).

### Acceptance

1. Against a scripted Soma endpoint configured with only endpoint and token, direct Go, CLI and the local socket host return the same v1 windows without inference. Verify host settings win in hosted mode and that the route is socket-only.
2. Test empty, unsupported server, invalid/missing fields, auth failure and cancellation. No invented zero, fallback, secret leakage or late result from an old route. Verify refresh cadence and expiry using a controlled clock, including reset during a pending refresh.
3. With fixtures, show one pinned row per reporting API at 74% and 75%, with two or more windows on one provider. Check scroll and resize, light/dark appearance, tooltip and VoiceOver duration and model-specific labels. Then return empty or failure and confirm Settings remains in place and the rows disappear.

No new dependencies, paired/remote endpoint, provider account management, manual refresh control, forecasting, usage history or live inference. See the [implementation plan](../plans/2026-12-21-provider-usage.md).

### Verification

- **Automated:** The final verification passed `go build ./cmd/callosum`, `go test ./...`, `go test -race ./...`, `go vet ./...`, `golangci-lint run ./...` and `golangci-lint config verify`. Earlier environment failures cleared when using the normal temporary directory; `go test ./...` passed on retry after an unrelated shell cancellation flake. `swift test --package-path apps/desktop-old` passed all 166 tests.
- **Native UI:** The [sidebar evidence](../evidence/0065-provider-usage.md) records offscreen native SwiftUI renders at 220 pt in light and dark, showing the latest labels and marks, flexible meters and aligned percentages. An earlier live-window pass verified footer placement, scrolling, resizing, warning thresholds, and row removal after empty results, but the latest presentation was not rechecked in the live window. The earlier pass inspected accessibility values; the visual tooltip and actual VoiceOver speech were not verified.

---

## Desktop skill invocation (0066)

**Status:** Accepted for implementation by the desktop skill invocation request. Extends [0028](0002-configuration-and-models.md#skills-0028) and [0059](0009-assistants.md#one-assistant-across-projects-0059); related to [#19](https://github.com/cheetahbyte/project-callosum/issues/19). Evidence: those contracts and `MessageField` at `3ea3f32` (Return sends, Shift-Return edits).

Type `/skill` at the start of the existing composer to browse names, sources, and descriptions. Filter after `/skill `; choose with the keyboard or pointer. Choosing only completes the command in the draft. Add a message and explicitly send `/skill NAME MESSAGE`; only `MESSAGE` is in the transcript. Escape dismisses the picker without editing the draft. Incomplete commands never send. Ordinary prompts do not change.

Main assistant chats see user skills only. Project assistant chats use their own checkout; coding chats use their conversation checkout. User skills win collisions. List usable, unshadowed skills only; each send resolves the named skill afresh at the runtime. Missing or invalid selections refuse the entire send and leave the draft available. Existing automatic assistant discovery and profile pins still apply. The selected body is labeled system context for one send, not a hint, profile change, tool grant, or instruction replay. Text-only steering cannot invoke skills.

Non-goals: changing the layout, invocation from other clients, skill installation/distribution, or multiple picks per desktop send.

### Proof

- Temporary user and project skills and a scripted provider verified labeled system context, refusal before dispatch, and no replay in [runtime fixtures](../../internal/runtime/desktop_skills_test.go) and [hosted bridge fixtures](../../cmd/callosum/bridge_test.go). The project chat also works while a separate assignment holds the checkout writer, without supplying tools to that turn.
- Desktop fixtures verified completion without sending, ordinary prompts, exact draft retention on refusal, and typed transport. The combined Go build, tests, race tests, vet and lint and the full Swift suite passed on `main` with [0067](#desktop-subagents-0067). No live inference was used. Native keyboard, pointer, and VoiceOver behavior were not manually verified.

---

## Desktop subagents (0067)

**Status:** Accepted for implementation at the user's request · **Milestone:** M8

When the displayed conversation has something to report, show an **Overview** card at the top right below the toolbar. It stays in view when users scroll, type, click elsewhere, or the work finishes. There is no popover arrow or full-height pane. It opens where it fits beside the transcript. Elsewhere it starts as a one-line pill, and when opened its height is added above the messages, which scroll under it; leave the composer clear.

The card has up to three sections, each shown only when it has content:

- **Changes.** The checkout's branch and the added and removed lines of its review; choosing it opens Review. Untracked files are counted separately because the review lists them without contents, and a cut diff makes the counts lower bounds (≥). The review reloads when a turn settles, when the conversation changes and when the app becomes active. Assistant chats have no Changes section.
- **Context.** How much of Callosum's context limit ([0011](0004-storage-and-context.md#context-management-experiment-0011)) the saved turns take up in the next turn, from the optional `context: {bytes, limit}` of `read conversation`. Shown as a bar and a percentage. It is not the model's token window.
- **Subagents.** One line each: a friendly name such as “Quiet Otter” and its state, with the brief as a tooltip and nested work indented. Failed, cancelled, interrupted, stopped and unresolved states stay distinct. The runtime derives the name from the agent ID, so it is stable but not unique; it is a label, never an identifier. Rows do not expand; run details are in Activity.

The toolbar can hide or show the card.

Read the runtime’s durable delegation links ([0014](0001-execution-and-recovery.md#delegation-0014)), not transcript prose or tool calls. Read on conversation entry, when a tracked turn starts or settles, and when shown again. While visible or waiting for the first delegate, poll only during tracked work or when the latest durable read reports a running delegate. Do not poll a hidden, inactive, or settled conversation, and never show stale rows after navigation. Reopen the conversation or toggle the panel to recheck work started elsewhere. Missing data or a read failure is not a verified empty roster. No changes to delegation controls, the composer, the inspector, or the updater.

### Proof

The checks below predate the Overview card and describe the earlier Subagents panel, except where noted.

- `go test ./internal/runtime -run TestReadConversationReportsContextUsage` checks context usage against the terminal's figures and its growth over two turns (Overview card).

- `go test ./internal/history ./internal/runtime -run 'TestConversation(Delegations|Subagents)'`
  passes. The gated runtime fixture checks real briefs, nesting, live and saved
  outcomes, cancellation and reload. The history test distinguishes unresolved
  and recovered runs without inferring an outcome from disconnect.
- `swift test --package-path apps/desktop-old --scratch-path apps/desktop-old/.build/subagents-panel-qa/swift`
  passes, including decode, summary, and refresh-policy tests.
- An offline scripted helper drove the real desktop window in light and dark. The assistant chat panel appeared without a click, kept **3 running / 1 done** through typing, scrolling, and an outside click, then stayed at **3 done** after settling. Helper reads stopped once settled. A nested failure was visible in the expanded panel at the minimum window width (760 pt), with the transcript and draft still accessible. Switching to an empty chat removed the old roster; returning and toggling restored it. The coding chat showed four icons and **4 done**. Local screenshots and script results are under `apps/desktop-old/.build/subagents-panel-qa/`. No live inference was used.

---

## Menu bar assistant (0068)

**Status:** Accepted for implementation at the user's request · **Milestone:** M8 · #19

An assistant should be reachable without bringing its window forward. Callosum adds a menu bar item showing the assistant's silhouette as a monochrome icon. Clicking it opens a small chat: the recent messages as bubbles under the avatar and name, and a focused message field. Return sends. The avatar shows the activity and the reply streams into its bubble. The panel grows with the conversation up to a limit, then scrolls. It shows the last 30 exchanges; **Open Chat** continues in the main window.

- The panel opens centered under the icon, without bringing the main window forward. The icon is a chevron on a light pill while the panel is open. The panel is the system's Liquid Glass, with a tint that keeps text readable over any window. In the MyGo app it is as tall as the latest exchange, up to a limit; earlier messages are above it and blur as they scroll under the face. It grows out of the icon while the avatar turns from the outline into its colors and drops into place, and closing reverses this. The MyGo app follows the timing measured from the Codex app's menu bar chat (`apps/desktop/flight.go`). With Reduce Motion the panel only fades. A click on the icon always closes an open panel, however short the tap. Clicking the icon again, clicking elsewhere or pressing Escape closes it.
- The panel uses the assistant's one saved conversation ([0058](0009-assistants.md#standalone-assistant-chats-0058)): the same draft, live reply, default model and failures as the main window. It has no state of its own and changes nothing about what the main window shows.
- **Settings → General** chooses the one assistant the item stands for. The panel has no switcher. The choice is remembered on this Mac. If a local assistant is gone, the first local one is used. A paired assistant's choice includes its host. Removing the host never redirects the panel to another runtime, even if an assistant there has the same ID.
- Closing the main window keeps Callosum, and any work it runs, going while the menu bar item is shown. Quitting the MyGo app leaves runs going on their host ([0085](0007-hosting-and-connectivity.md#background-chats-0085)); quitting the SwiftUI app ends local ones.
- A blue badge counts that assistant's replies that finished while its chat was not in front, in the panel or an active main window. That includes reports on work the assistant started. Replies the user stopped don't count. Looking at the chat clears its count. The MyGo app remembers the last reply seen, so its counts survive a relaunch. The SwiftUI app starts at zero.
- **Settings → General → Start Without Opening the Window** launches Callosum into the menu bar only, without a Dock icon or taking focus. Opening the window brings the Dock icon back. Right-clicking the item offers **Open Callosum**, **Settings…** and **Quit Callosum**.
- **Settings → General → Show in Menu Bar** removes the item. Closing the window then quits, as before.

Built-in and custom avatars use the outline and eyes from Bot Mascot’s `BotSilhouette` with the same shape as the full avatar. Missing or invalid avatars fall back to the chat silhouette. Not included: voice, a global shortcut, launch at login and system notifications. Closing the panel does not stop a reply.

The MyGo app takes over these settings of the SwiftUI app once. A waiting question ([0082](0001-execution-and-recovery.md#interactive-questions-0082)) shows in its panel too.

### Proof

- `go test ./apps/desktop -run 'MenuBar|Tray|Panel'` covers the MyGo app: the timing of the animation, sharing the conversation without changing the main window, stopping, unread counts, a missing hosted assistant, settings after a relaunch, and the icon.
- `swift test --package-path apps/desktop-old --filter MenuBar` covers sending without changing the main window, sharing the conversation with it, the fallback when the chosen assistant is gone, ending work on quit, unread counts, and matching silhouette geometry for presets and custom avatars.

---

## Live reply activity (0076)

**Accepted for implementation** · #19 · [observability](0001-execution-and-recovery.md#observability-0003), [work history](0004-storage-and-context.md#connected-work-history-0008). At fa4f8fb `ReplyWork.status` can display “Running commands” for minutes without showing which command or whether more operations have started.

Expand a working reply in place. Show the current phase and elapsed time even during silence, recent ordered operations with durations, commands and paths, bounded live stdout and stderr, model request counts and reported usage. Keep Stop available. Distinguish cancellation, loss of contact and failure; show the safe cause inline. No extra inference or command reruns.

Command and output previews are private, bounded and transient, not ordinary diagnostics or saved history. Hide obvious secrets, discard control sequences and indicate truncation. Never send previews to unrelated clients. Preserve ephemeral behavior. Do not infer death from silence, or imply success for unconfirmed work.

Check with a scripted model running a blocked command: inspect output before exit, close and reopen the disclosure without restarting work, cancel and confirm the status. Verify a failing run reports a cause and no preview enters ordinary logs or saved history. Unrelated features such as notifications, process management and arbitrary terminal input are out of scope.

### Reopened replies

The transcript keeps `activity` for existing readers. Its optional `changed_paths` names up to 100 files the turn wrote with its tools, sorted. Changes made by shell commands are not among them. Its optional `activity_summary` groups operations by tool and, when known, desktop action in first-use order. Counts show failures and uncertain effects. Older desktop operations do not record a verb, so show the combined count rather than guessing which were clicks or inspections. Live previews can name the action but never show typed text. Keep the **Screenshots** row independent of the summary.

### Client interface

The runtime sends `inference.EventActivity` to a run's observer only when the request sets `Config.Activity`. Delegated children and sessions a chat starts inherit it; each event names its own run. Other clients, hosted event logs and the interactive terminal never receive one.

A program that starts `callosum` opts in with `CALLOSUM_ACTIVITY=stderr`. Streamed runs then write lines of `activity ` followed by one JSON object to stderr, among the ordinary lines. An older command ignores the variable. Do not log these lines, and do not set the variable where stderr goes to a log.

- **Totals:** `run`, `parent_run`, `requests`, `usage` (`input`, `output`, `cache_read`, `cache_write`; absent until reported) and `usage_partial`.
- **Operation:** `run`, `parent_run` and `operation` with `id`, `parent`, `tool`, `phase`, `outcome`, `elapsed_ms`, `shell_status`, `exit_code`, `command`, `cwd`, `path`, `stdout`, `stderr` and `truncated`. Each replaces the previous one with the same `id`.

An operation is sent when it starts and finishes, and at most every 500 ms while new output arrives. Clients count time during silence themselves. Each stream keeps its latest 8 KiB, a command its first 2 KiB. File contents, search patterns, scripts, delegation briefs and MCP arguments are never previewed.

---

## MyGo desktop (0087)

In progress, directed by Leonhard on 2026-12-23: replace the SwiftUI app with a Go app built with [MyGo](https://github.com/egoist/mygo), and follow the layout of the Codex app closely. The SwiftUI app was removed on 2026-12-24. MyGo is a beta; its version is pinned in `go.mod`.

The app is a client. It reads saved work through the runtime API and starts, follows, steers and stops runs through the [hosted client](../../internal/hosted/client/local.go), which also decides which host owns a conversation. It never opens the database or runs inference itself.

### First slice

- The sidebar lists projects, pinned chats and recent chats of all projects, with search. The first launch takes over the project list of the SwiftUI app without changing it.
- When a host accepts the first message of an unnamed ordinary chat, it asks DeepSeek V4.1 Flash through that runtime's Soma account for a short title in the user's language. This can use a different upstream from the chat. The request runs in the background with just the first 1,000 characters, no tools, files or history. The [original thread title](0010-projects-and-sessions.md#conversation-first-projects-0046) stays visible until a title is saved. Hover shows the original, and sidebar search and ⌘K match either. A missing model, failure, timeout or host shutdown leaves the original in place. No setting, model fallback, retry or backfill on read.
- Projects expand in place to their five latest chats, with **Show more** for the rest. The app remembers which are open.
- Each assistant has a row below **New chat** with its own outline, a spinner while it works and a count of replies not seen yet, including those that another client or finished project work caused. The row opens its main chat ([0058](0009-assistants.md#standalone-assistant-chats-0058)), which runs in the home directory's host and keeps a model of its own. Work it started in projects is linked below the reply.
- An assistant's chat looks like a messenger: its animated mascot and name float over the top, your messages take its color (darkened until white text is readable), and each update and answer is a bubble of its own. Tools show only while it works. The first message and those after a pause of an hour are dated, and a line marks replies that were unread when the chat was opened. The name opens the choice of model.
- Assistants of paired hosts ([0074](0007-hosting-and-connectivity.md#multi-runtime-desktop-0074)) are listed after this Mac's, with the host's name. Their chats, files, models and stops go to their own host over its pinned connection, and never fall back to this Mac. Project work they did there can be read, not continued. Hosted runs cannot ask questions ([0082](0001-execution-and-recovery.md#interactive-questions-0082)). The pairings and Keychain items are those of the SwiftUI app; macOS asks once before this app may read them. An unreachable host keeps its assistants in the list, marked offline.
- Settings fill the window: the Soma account of this Mac, provider usage, notifications, keeping awake, opening at login, color mode, glass, shortcuts and paired hosts. Every setting shown has an effect. The switches are the system's own. The sidebar shows the window's material under a tint unless that is turned off.
- Notifications tell about runs that ended in coding chats and about new assistant messages, each with its own switch. They cover chats of this Mac's listed projects and of paired hosts, also when a chat was never opened here. A chat in front of the user stays quiet, each run is announced at most once, and what was there at launch is not news. A click opens the chat. If macOS refuses, Settings says so and links to System Settings. The app must be running: chats of this Mac are read every 10 seconds, those of hosts every 30.
- The menu bar item ([0068](#menu-bar-assistant-0068)) opens the chat of one assistant in a small panel. While it is shown, closing the window only hides it.
- Releases update themselves with MyGo's updater. They check daily, or from the app menu, the menu bar item and **Settings → General**, and show what changed before they install. An update must be signed with the update key; if a new version does not start, the previous one comes back. Copies built on the Mac they run on never update themselves. The builds and their notes are at `downloads.orbiq.one/callosum`, a Cloudflare R2 bucket: the updater signs in nowhere, so anyone with the address can download them.
- A question an assistant or its project work asks ([0082](0001-execution-and-recovery.md#interactive-questions-0082)) shows as a card above the message field of the originating chat, and a mark in the sidebar while that chat is closed. Choose an option by click or number, or write an answer, and send it. A recommendation is never preselected. **Skip** answers that the user skipped the question and the assistant should use its own judgment. Closing the card answers nothing: the question keeps waiting, and opening the chat or its status shows it again. A waiting question survives a relaunch, and an answer that came too late says that it was not used.
- A new chat needs a project. The app starts a missing private host ([0086](0007-hosting-and-connectivity.md#desktop-runtime-readiness-0086)) before it sends. A refused message returns to the composer. After an unconfirmed start, sending the same message again repeats its request ID.
- A reply streams as Markdown under a collapsed status with elapsed time, tools and earlier updates. The composer steers a live run; its button stops it when empty. Closing the app leaves the run going, and opening the chat follows it again.
- Code Review shows the uncommitted changes of the chat's checkout.
- The composer picks a model and effort and attaches files. **Full access** is a statement, not a choice: agents are [trusted by default](../adr/0011-trusted-agents.md).

Controls of the Codex app that Callosum has no behavior for are left out instead of shown without effect.

### Not yet

Creating and editing assistants, avatar proposals, skills, subagents, the Soma connection of a host, Computers, background services. The SwiftUI app had these; use the CLI until they are here.

### Proof

[Runtime tests](../../internal/runtime/short_title_test.go) cover title generation, failure and reload. The [desktop test](../../apps/desktop/sidebar_title_test.go) checks the background update, hover, search and relaunch.

`go test ./apps/desktop` drives the app without a window against a real durable host, history and Git checkout, with a loopback model provider: reply and relaunch, follow-up, stop, closing during a run, steering, refusal, pinning, review, search, model choice, assistants’ chats and unread replies, questions, settings, Soma sign-in, notifications, the menu bar, a second paired host over TLS, and expanding projects. Set `CALLOSUM_DESKTOP_SNAPSHOTS` to a directory to also save what they show as images. `go run -tags preview ./apps/desktop` shows the question card alone with made-up questions.

---

## iPhone app (0088)

In progress, directed by Leonhard on 2026-12-24: use the assistants of a computer from an iPhone. The design follows the prototype he approved that day.

The app is a client of one paired runtime ([personal runtimes](../adr/0012-personal-runtimes.md)). It runs no inference and keeps no history. [Pairing](0007-hosting-and-connectivity.md#client-onboarding-0073), pinned TLS and revocation are those of every [remote client](0007-hosting-and-connectivity.md#remote-clients-0017).

### First slice

- Pair by pasting the text of `callosum device invite NAME`. A used, expired or foreign invitation is explained. The credential stays in the Keychain, and removing the computer deletes it from the phone.
- Assistants are at the top with their own animated mascots. One that waits for an answer says its question. Project chats are listed below by project; those without an assistant have no mascot.
- **All**, **Waiting**, **Working**, **Failed** and **Done** filter the chats. An assistant is never done, so it shows only under the first four. A stopped run counts as done.
- An assistant’s chat streams its reply. A message sent during a turn steers it; the button stops the turn while the field is empty.
- Questions of an assistant or of project work can be answered with an option or own words, or skipped. A recommendation is never preselected.
- Project chats can be read and their questions answered. Continuing them is left to the computer: each checkout has its own host, and routing a paired client to it is undecided.
- iOS suspends an app that is not in front. The run goes on at its owner; returning reads the chat again and follows a turn that is still live.
- A refused message returns to the field. After a lost connection the same text keeps its request ID, so sending it again never starts a second turn.

The host serves two additions to paired clients and its socket: recent chats of all projects, and waiting questions with their answers. See `internal/hosted/wire/threads.go`. An older host is recognised, and the app says that it needs an update.

### Not yet

Notifications while the app is closed, attachments, choosing models, creating assistants, continuing or starting project chats, several computers, reading chats offline, scanning an invitation, iPad layouts and the App Store. TestFlight builds are uploaded with `scripts/release-ios.command`.

### Proof

`go test ./apps/ios/phone` drives the app without its interface against a real durable host over TLS, with a loopback model provider: pairing, streaming across a suspension and relaunch, a question, stopping, a project chat of another checkout, a message sent while the host is away, a used invitation and revocation. `go test ./internal/hosted -run TestPairedClient` covers the host.

---

## Desktop navigation (0089)

Proposed extension to [the desktop](#mygo-desktop-0087), M8, #19. The reference is the Mac app in Codex mode inspected on December 24: search spans chats, actions and project files, and activity is reachable without leaving the conversation.

- Open search from the keyboard, choose a chat or action, or find a local project file by name. Escape returns to the draft without submitting. Chat and action results must not wait on disk access.
- File results are local to the selected Git workspace. List tracked and non-ignored untracked paths, not contents. Bound the work and ignore late results after switching projects. Reveal in Finder without opening or attaching. Without a local checkout, search still works for chats and actions.
- Keep an attachment and skill menu beside the draft. Selecting a skill must keep existing text. Show active work in the sidebar and keep review scoped to the current checkout.
- A new chat gives the message a row above the controls. In a chat the composer is one row until the text wraps, and stays tall until the draft is empty.
- Name the files an answer wrote under it, live and after a reload, and lead from there to the uncommitted changes. Do not show line counts for one answer: they are not recorded.
- A finished answer sums its steps up in one line that opens into the single steps. Commentary stays out of it.
- Projects and Recents collapse independently. Search temporarily reveals results in Recents and restores its previous state when closed.
- Start a chat outside any project from the project menu or the command palette. These chats share one private folder, `chats` in the data directory, because a chat may change its folder without asking. They are listed under Recents and have no code review.
- Sum a saved chat of this Mac up beside it: the uncommitted changes of its folder and the files sent in it. The summary is a column while the window has room, else its button opens it over the chat. Hiding it is remembered.
- Keep tabs beside each chat, for its changes and for terminals. A terminal is the user's own login shell in the folder of the chat, not a tool of the agent: nothing in it reaches a model. It runs until its tab or the app closes, also while another chat is shown, and is not restored.

Check with two local projects, an ignored file and an unsent draft. Switch projects, verify the old paths disappear, open and dismiss search, pick a skill, add and remove a file, and toggle activity and review. No new model requests, permissions, remote file browsing or persistent search index.

---

## Today view (0092)

**Status:** Accepted · M8 · [#25](https://github.com/cheetahbyte/project-callosum/issues/25)

Return to several projects and see what needs you, what is running and what finished, without opening chats one by one. Today reads recorded work from the runtime. It sends no model request and creates no work.

At `bd8a336`, the pieces exist separately: [waiting questions](0001-execution-and-recovery.md#interactive-questions-0082) through [`ReadUserQuestions`](../../internal/runtime/questions.go), each with conversation, run, assistant and project; responsibility results through [`ReadInbox`](../../internal/runtime/inboxread.go) as in the [inbox spec](#ade-inbox-0039); active runs in the [hosted runtime](../../internal/hosted/run.go); and a per-project Priority group in the [desktop sidebar](../../apps/desktop/sidebar.go). Nothing combines them across projects.

### What the user sees

Open Today from the desktop. Three sections, newest first, each row naming the conversation and, when present, the assistant and project:

| Section | Example row | Opens |
| --- | --- | --- |
| Decisions | Ada · callosum · "Squash or merge `fix/login`?" | The question in its chat, ready to answer |
| Active | Ada · callosum · Running tests · 12 min | The live run in its chat |
| Recent outcomes | Rex · website · Nightly links check · Failed | The completed result in its chat |

- A row opens the recorded conversation on its originating runtime and checkout, including direct coding chats without an assistant. Never fall back to a chat by title, checkout or assistant. A missing or archived target shows "Conversation unavailable" and stays put.
- Answering a decision uses the existing answer path; the row leaves Decisions only after the runtime commits the answer. A question closed by interruption or timeout moves out with that reason.
- Outcomes include results of responsibilities and external triggers ([#29](https://github.com/cheetahbyte/project-callosum/issues/29)) and finished coding runs. Each source item appears once.
- Active shows elapsed time and the latest activity. Long silence is a suspected stall, never a failure ([product decision](../../PRODUCT.md#long-running-agents)).

### Constraints

- The runtime owns the combined list and its ordering; the desktop renders it. Expose a direct runtime read to the desktop. Use the same checkout identity as [project overview](0010-projects-and-sessions.md#project-overview-0096).
- Use the question ID for each pending decision and suppress the corresponding Active row until the run resumes. Key work by its run ID even when a responsibility trigger also references it. Reconnecting or refreshing replaces the list from a fresh read; it never appends. A run that finishes while a client is away appears once in Outcomes and not in Active.
- No prompts, memory, tool output or secrets in rows. Summaries are recorded titles and outcomes, not new inference.
- A stale response never navigates: if a newer read or a navigation started meanwhile, drop it. Preserve unsent drafts when opening a row.

### Failure and reconnect

If the runtime is unreachable, keep the last list marked stale with its read time, and disable answering. On reconnect, read once and replace. A dead owner's questions show as unanswerable rather than disappearing silently. Errors name the failing source; the other sections still render.

### Non-goals

Unread markers, notifications, background polling beyond reconnect, dismissal or snoozing, cross-runtime aggregation, and generated summaries.

### Acceptance checks

Use two local projects, a controlled clock and direct runtime calls without a client or credentials, then confirm the same rows in the desktop app.

1. Start a coding chat whose run asks a question, a second run that stays active, and a completed responsibility trigger. Read Today: exactly one row each, with correct project, assistant and conversation IDs. The read adds no model request.
2. Open the decision from Today in the desktop, answer it, and verify the answer reaches the original run and the row leaves Decisions. Opening a row whose conversation was removed shows "Conversation unavailable".
3. Disconnect the client, let the active run finish and fire another trigger, then reconnect twice. The finished run appears once in Outcomes, not in Active; the trigger appears once; opening it shows the saved result without a model call.
4. Restart the runtime. A fresh client reads the same outcomes offline; a question whose owner died shows as unanswerable.

### Decision

Show the last seven days of outcomes, newest first, capped at 50. A Friday failure remains visible on Monday without per-client read state.

---

## Proposed · Review and continue work across runtimes

**Status** · Proposed for M8, 2026-12-29. Extends [Today](#today-view-0092) beyond one runtime and [chat destinations](0008-computers-and-workspaces.md#chat-destination-0097). See the [workflow evidence](../research/codex-desktop-workflows.md) and [implementation plan](../plans/2026-12-29-codex-workflows.md). Existing limits remain in force until the corresponding changes are accepted.

**Outcome.** Start directly in a project or give an assistant an assignment. Close the Mac when the work can run independently. Return to the same conversation, answer any question, inspect the change and request a correction in the original checkout. Keep local-only use fully supported.

### Behavior

1. A project can remember an explicitly chosen runtime and workspace. Keep per-chat overrides. Show the effective destination and any known dependence on this Mac before sending. Distinguish an unavailable runtime, an offline Computer and an unverified dependency. A connected host alone cannot establish that the laptop may sleep.
2. A new chat can inherit defaults. A saved conversation retains its own effective Soma upstream, model and effort until explicitly changed. Distinguish sources with identical model names. Preserve independent assistant preferences. Never assume a provider identifier guarantees a particular billing subscription.
3. During an ordinary switch, preserve the draft, caret, reading position and selected tools for that conversation. Keep following live output only when the reader was following it. Explicit navigation to a question or run opens the requested item. Keyboard input resumes in the intended control.
4. Recents, Today, links and notifications refer to the same owner, conversation and run. Today combines independently authorized sources and distinguishes unavailable or stale sources from empty ones. Preserve the existing exclusion of prompts and raw tool output from summaries. A decision is resolved once by its owner.
5. Review shows bounded, uncommitted changes from the exact checkout that received the edit. Identify the source, revision and any truncation. Feedback on a selected line retains its side and real file line. Check that the selected content still matches before delivering it with the user's follow-up. Keep unsent comments on refusal.
6. For work an assistant started, open the linked coding session and route feedback back to the responsible assistant with that session identified. On settlement the assistant receives the result and reports it in its main conversation without a reminder. A directly started chat continues directly.

### Failure and cancellation

Keep the [owner and target distinct](../adr/0014-computer-roles.md) and [never move work on disconnect](../adr/0015-unified-client.md). Reattach to the accepted run, or reconcile an uncertain start by its original request identity. Explicit Stop targets that run only. Respect [held queues and uncertain operations](../../PRODUCT.md). No automatic replay, provider fallback, arbitrary client-supplied path, inference on read or new retention for ephemeral work. Older peers keep their existing capabilities and explain unsupported actions.

### Acceptance

- Run the same task locally, on a paired host and on a Computer of a paired host. Verify one write in the intended checkout, one outcome and no replay after two reconnects. Also test a local owner with a paired Computer and a remote owner that needs the laptop.
- Interleave two conversations with different Soma selections. Reopen, type immediately, resume at the earlier turn and verify both effective targets at the provider boundary.
- Hold a question on one of two hosts, answer from Today and race a second answer from the other client. Only the waiting run consumes it. Disconnect one source and verify the other remains usable.
- Review a deletion in the second hunk. Modify that file elsewhere, refuse the stale comment, reselect, correct and retest. Check the original checkout and assistant report after reload.
- On separate hardware, confirm work finishes while the laptop sleeps. A hidden or closed window on the same machine is insufficient proof.

### Non-goals

Automatic host migration, file synchronization, a new trust policy, remote interactive shells, push or publication, and a client rewrite. Additional Codex workflows are sequenced separately in the plan.
