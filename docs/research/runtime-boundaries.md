# Runtime boundaries across local worktrees

Read-only architecture audit, 2026-12-20, against `main` at `9016e1f` ("enforce headless runtime dependency boundaries"). The rule being checked is [runtime ownership](../engineering.md#runtime-ownership): a client collects input, chooses an explicit grant, passes credentials and paths, translates signals and renders typed events. The runtime owns admission, permissions, model configuration, tool selection, jobs, delegation, scheduling, recovery, cancellation and notifications. A CLI-only test is not enough.

The main runtime refactor is already underway separately. This note lists what the refactor has to absorb so that the branches can merge. It does not propose a full runtime API.

## Scope and method

- `main`: `cmd/callosum`, `internal/{hosted,history,inference,delegation,localtools,automation}`.
- Committed branch diffs (`git diff main...callosum/<b>`): `m34-automation`, `m42-remote`, `m5-computers`, `m5-workspaces`, `m6-terminal`, `m7-assistants`, `m8-ade`, `m8-review`, `terminal-stop`, `daily-switch` (includes `axon-daily`), `daily-skills`.
- Uncommitted worktree changes: `daily-code-mode`, `daily-mcp`, `daily-config`, `daily-jobs`, `daily-recall`.
- `runtime-core`, `daily-acceptance`, `axon-context`, `axon-limits`, `axon-tools` and `axon-resume` are already merged into `main` and have no committed work of their own.

Limitations: I sampled the diffs and did not read every file. I ran no builds, tests or lint, and no live inference. Swift code was inspected but not built. Each finding below says whether it was observed directly or inferred.

## Summary: adapter or leaked policy

| Branch | Client and adapter code (fine) | Backend policy outside the runtime |
|---|---|---|
| `main` | flag parsing, usage, `stream`/`report` rendering | **Durable run orchestration, delegation tree, recorder and grant-to-tool policy live in `package main`** (F1) |
| `m6-terminal`, `terminal-stop`, `daily-switch` | `internal/terminal` session, rendering, line editor, tty, signals; the `Transport` interface | Its only transport runs the CLI as a subprocess and parses diagnostics (F2). `--live-follow-up` adds admission policy to `cmd` (F1). The workspace scope lowers the grant only on the client side (F7) |
| `m8-ade` | SwiftUI views, `AppModel` | `CallosumKit` parses the human-readable output of `resume`/`history` (F2). It runs `git worktree list` itself |
| `m34-automation` | flag parsing, `reportEvent`/`reportOutcome` | Admission (deduplication, fingerprint match, bind, accept), the journal adapter and recovery are in `cmd/callosum/automation.go` (F4) |
| `daily-config` | `showConfig` rendering | Which model a continued or handed-off conversation binds to (`keepSavedModel`) is decided in `cmd` (F5) |
| `m7-assistants` | subcommand parsing, status output | Its own copy of data-directory resolution (F6). `cmd` chooses the capability set (F8). `Store.DB()` hands out a raw `*sql.DB` (F8) |
| `m5-workspaces` | `cmd/callosum/workspaces.go` (74 lines) | Its own copy of the data directory (F6). Its package name collides with another branch (F7) |
| `m5-computers` | `cmd/callosum-computer` control socket (JSON lines) | The hub logic is internal (good). The control protocol types live in `cmd` (minor, F9) |
| `m42-remote`, `m8-review`, `daily-mcp`, `daily-code-mode`, `daily-skills`, `daily-recall` | thin or no `cmd` code | No leak observed. Each adds another spelling of grants (F3) |
| `daily-jobs` | `cmd/callosum/job.go` acts as a client of `jobs.Manager` | **None observed. This branch is the pattern to follow** |

## Findings, ranked

### F1. The durable run lifecycle is owned by `package main` — Strong, high confidence, top blocker

Observed in `main`:
- `cmd/callosum/history.go:199` `savedInvocation` opens the tools, history and policy, accepts the turn, wires the recorder and delegation tree, calls `inference.RunDurable`, handles store failure, finishes the turn and decides whether descendants outlive the root (`tr.outlives`, the drain handoff).
- `cmd/callosum/history.go:355` `accept` runs recovery first, refuses a handoff while the conversation is live, and **turns a message to a live conversation into a contextual follow-up** (sets `SideFollowUp`). That is admission policy.
- `cmd/callosum/record.go:22` `recorder` maps inference callbacks to history. It persists an accepted cancellation and stops the subtree on `StateStopping` (`record.go:65`), and it settles write and edit operations using digests.
- `cmd/callosum/delegate.go:29` `tree` covers the child lifecycle: launch, stop sweep, idle/wake, drain, shutdown.
- `cmd/callosum/policy.go:18-75` `newPolicy`, `parentGrant`, `modeTools` and `childTools` define delegation admission and the tool set of each grant mode.
- `internal/hosted/host.go:62` `hosted.Inference` can only run a text-only `inference.Run`. Hosted clients cannot reach durable, tool or delegating runs, because that code sits in an executable that runtime code may not import (depguard rule `headless`).
- Tests: `cmd/callosum/delegate_test.go` (23 tests) and the recovery, steer and handoff tests re-run the test binary as the CLI (`fixture_test.go:193`). Nothing outside `cmd` tests the tree's stop, drain or store-failure behavior. `internal/inference/*_test.go` exercise `RunDurable` with fakes, not the real recorder and tree.

Feature trace (live follow-up): `daily-switch` adds `--live-follow-up` (`cmd/callosum/main.go` parse, `history.go` `accept`) so the terminal can pin a side question to the run it is showing. The rule "require this live run, never fall back to a continuation" is therefore written in `cmd`. Only a client that runs the CLI can use it. The ADE and remote clients would have to copy it.

Cost: every new client (hosted, terminal in process, ADE, assistant) has to either re-run the CLI or copy roughly 1,000 lines of lifecycle code. Every daily branch (`daily-config`, `daily-recall`, `daily-code-mode`, `daily-skills`) edits `cmd/callosum/history.go` or `main.go`, so they also conflict with each other.

Minimal seam: move `savedInvocation`, `accept`, `recoverRuns`, `recorder`, `tree` and `policy.go` unchanged into an internal package behind one entry point. The input is a typed request: prompt, conversation, side-of or handoff, explicit grant, budget, retention, request ID, max context, workspace path, model config. The output is a run handle with typed events and a result. Have it emit typed notices (recovered, unknown effect, follow-up, handoff) instead of `fmt.Fprintf(diagnostics, ...)`. The CLI keeps only flag-to-request mapping and rendering. `hosted.Options.Run` can then accept the same entry point.

Counterargument: the code is deep, well tested and correct today, and moving it carries risk. That risk is why the move should be done verbatim first, with the CLI tests kept as characterization tests, plus the direct tests listed below.

### F2. Clients reach the runtime by running the CLI and parsing human text — Strong, high confidence

Observed:
- `daily-switch:internal/terminal/cli.go:37-55` builds argv such as `--live-follow-up RUN resume ID PROMPT` and runs `os.Executable()` (`cmd/callosum/interactive.go` `session`). Lines 196 and 236 classify results by matching `callosum: ... ; nothing was sent` and by scanning `key=value` diagnostics. `Result.Elapsed` and `Tokens` are "display values from the command's report".
- `m8-ade:apps/desktop/Sources/CallosumKit/Callosum.swift:50-120` parses the output of `resume` (tab-split) and `resume ID` (prefixes `user: ` and `assistant [`). Its own comment at :58 says a prompt starting with `user: ` "splits a turn wrongly". `FollowUp.swift:65-70` and `History.swift:160-254` parse progress lines and `history` output by prefix and field.

This is exactly the "shelling out to Callosum, parsing diagnostics" that the engineering guide forbids. Any wording change in `cmd` silently breaks two clients, and no Go test covers those clients.

Adapter versus policy: the terminal's `Transport` interface (`internal/terminal/transport.go`) is a real seam and worth keeping. The problem is that its only adapter is the CLI. The ADE has no seam at all.

Blocker: `internal/hosted/wire` only has start, snapshot, cancel and events, for text-only runs. Neither client can switch until there are typed operations for listing conversations, reading turns, reading a run record, reading path history, steering, asking and following up. These are read models that `history` already computes for `work.go` and `history.go`.

Minimal seam: (a) add an in-process `Transport` adapter backed by the F1 entry point, so the terminal stops spawning itself. (b) Add those typed reads to the runtime API and wire, and point `CallosumKit` at the socket that `hosted`/`m42-remote` already serve. Until then, give `resume`/`history` a versioned `--json` output as an explicitly temporary contract, so the parsers do not depend on prose.

### F3. Grant vocabulary is defined at least seven times, with three spellings and two rankings — Strong, high confidence

Observed:
- `internal/inference/durable.go:20-22` defines `Access`: `none | read_only | allow_write | allow_native`.
- `internal/history/work.go:30` defines `grantModes` (same strings, its own validation) and `:234` has special handling for `allow_native`.
- `cmd/callosum/policy.go:53-75` maps each mode to tool names, and that mapping is authority. `internal/history/delegation.go:144` repeats "none or read_only" for children. `internal/inference/tools.go:99` repeats it in the delegate tool schema.
- `terminal.Access` and `workspace.Grant` (`daily-switch:internal/workspace/workspace.go:15-28`): `"" | read-only | allow-write | allow-native`, with its own `changes()`.
- `m42-remote:internal/remote/remote.go:64-93` has `Ceiling` `none | read | write | native` with its own `rank()` and `Allows`.
- `m8-ade` `ToolAccess` is spelled as raw CLI flags (`Callosum.swift:31`). `daily-mcp` `CheckMCP` requires `AccessNative`.

Change scenario: Code Mode or MCP needs a grant level or capability. Adding one means editing every list above, and the remote ceiling check can then disagree with what the runtime actually grants. Under ADR 0010, the security decision itself would be duplicated.

Minimal seam: one runtime-owned type that offers `Tools()`, `Allows(other)` (ordering) and `ChildMay(...)`. Clients map only their own spelling (a flag name, a Swift enum) to it. `remote.Ceiling` should be expressed as that type, not a parallel enum.

### F4. Automation admission and recovery are in `cmd` (`m34-automation`) — Strong, high confidence

Observed in `cmd/callosum/automation.go`:
- `:134` `scheduleAutomation` finds an earlier request by ID, matches the fingerprint, calls `automation.Bind` and `store.AcceptAutomation`, handles the race where another process accepted concurrently, and owns the run until settlement.
- `:207-248` `automationJournal` adapts the commits for intent, stopping and settlement.
- `:425` `recoverAutomationRuns` is called from `cmd/callosum/history.go` `recoverRuns`.

So the list of run kinds recovered on open is CLI code. A hosted runtime would never recover automation runs, and ADR 0001 (deployment parity) breaks. `internal/automation` (`Run`, `Bind`) and `internal/history/automation.go` are correctly internal. Only the orchestration leaked.

Contrast: in `daily-jobs`, `cmd/callosum/job.go` is explicitly "a second client of the runtime's jobs: it owns nothing", and start, stop and query are on `jobs.Manager`. Use it as the template.

Minimal seam: `automation.Schedule(ctx, store, spec, observe) (Outcome, error)` returns typed duplicate and conflict errors. The CLI maps those errors to exit codes. Recovery of all run kinds becomes a single runtime call made when the runtime opens.

### F5. Model selection for continued conversations is decided in `cmd` (`daily-config`, uncommitted) — Worth exploring, medium confidence

Observed: `cmd/callosum/config.go` `keepSavedModel` and `savedModel` decide whether a CLI or environment model overrides the model a conversation is bound to, and whether a handoff may switch (`switchModel`, `switchedFrom` in `durable`). `internal/config` correctly owns layering and precedence. `history` enforces the binding with `ErrMismatch`, which is good: enforcement sits at the point of action. Still, "a model from a configuration file is not applied to a continued conversation" is a model-configuration rule the runtime owns, and the ADE or a remote client would have to copy it.

Minimal seam: pass `config.Effective` with its sources into the F1 request, and let runtime admission decide whether to keep or switch. Counterargument: if F1 lands first, this moves along with `accept` at almost no cost. Do it in that order.

### F6. Data-directory and workspace identity are resolved in four or more places — Strong, high confidence

Observed: `main:cmd/callosum/history.go:19-40` (`CALLOSUM_HOME`, absolute check, `EvalSymlinks(cwd)`). Copies: `m5-workspaces:cmd/callosum/history.go` `callosumHome`, `daily-config:cmd/callosum/config.go:26,43` `callosumHome` and `workspaceDir`, `m7-assistants:cmd/callosum-assistant/main.go:172` `dataDir` ("as callosum does"), and `daily-jobs` `openJobs`.

Cost: the canonical workspace path is the `history.Binding.Workspace` key. If one client resolves symlinks differently, the same checkout splits into separate conversation and job namespaces, and nothing reports an error. A privacy check added to one copy (`secureDir` exists in `hosted`) does not reach the others.

Minimal seam: one internal function, roughly `home.Resolve(getenv) (dir, error)` and `home.Workspace(path) (canonical, error)`, where the client passes the path. This also removes the process-wide current-directory dependency the guide forbids in the runtime.

### F7. Merge collisions that block integration — Strong, high confidence

- **Package name**: `daily-switch` and `m5-workspaces` both add `internal/workspace` with unrelated meanings. One is a session's directory and grant scope. The other provisions and inspects Git worktrees. GLOSSARY defines **Workspace** as a working environment on a Computer, which fits `m5-workspaces`. Rename the `daily-switch` scope (for example to a client-side session scope), or fold it into the runtime request (below).
- **Grant lowering on `/cd`** (`daily-switch` `Scope`): only the client lowers write or native access to read-only outside the starting workspace. The subprocess CLI accepts any flag in any directory. For a local terminal this counts as a client "choosing an explicit grant", which is allowed. Once remote or ADE clients direct the same session, the binding from grant to workspace must be stored and enforced by the runtime. Worth exploring.
- **Migration numbers**: `main` has `0007_handoff.sql`. `m34-automation` adds `0007_automation.sql`. `daily-code-mode`, `daily-jobs` and `daily-recall` each add a `0008_*.sql`. `m7-assistants` embeds `internal/assistant/migrations/0010_assistants.sql` and migrates through `history.Store.DB()`. Each merge needs renumbering. Before merging `m7`, check whether two migration ledgers share one database (not verified).

### F8. Assistant capability choice and raw DB access — Worth exploring, medium confidence

Observed: `internal/assistant.Runtime` owns executions, approvals and memory, which is good. But `cmd/callosum-assistant/main.go:273-370` chooses the sandbox root, the worker and the capability map (`sandbox.read`, `sandbox.append`). The capability set is authority. A second client starting `work`/`tend` would have to rebuild it. `internal/history/extension.go` exposes `Store.DB() *sql.DB` and `Exclusive` locks to sibling packages. That respects the depguard rule, which applies only to clients, but it spreads storage ownership. Counterargument: the worker is a deterministic stub, so this may be acceptable until a real agent worker exists. Revisit when it does.

### F9. Minor and keep

- `m5-computers`: `internal/computer` hub, agent and wire are internal, which is right. The operator control-socket request and reply types are in `cmd/callosum-computer/runtime.go:38-60`. Move them next to `computer.Request` only when a second client (the ADE) needs them.
- `m8-ade` `Checkouts.swift` runs `git worktree list --porcelain`. That duplicates `m5-workspaces` `Inspect` (markers, hidden-file and private-commit checks). It is fine as display code, but it should use the runtime's workspace list once that exists.
- Keep as they are: terminal rendering, line editing and tty code; SwiftUI views; `m8-review` (67-line command over `internal/review`); `m42-remote` (internal only); `daily-skills` (selection policy is in `skills.CheckNames`, and the CLI passes the roots); `daily-mcp` and `daily-code-mode` (inside `internal/inference`, using the same `Access`); `daily-jobs`.

## Tests needed before each integration

Each test must avoid importing `cmd` and `internal/terminal`, and must not launch Callosum, as the engineering guide requires.

1. **Durable run (F1)**: through the new entry point with real `history` in a temp directory and a fake model: accept → tool call → finish. Live conversation → follow-up conversion. Pinned live follow-up refused when the run changed. Handoff refused while live. Cancellation persists `stopping` before the subtree stops. Store failure leaves the run unfinished. A child outlives the root and is drained by the deadline. Reuse the scenarios of `cmd/callosum/delegate_test.go` and `recovery_test.go` and keep those tests as CLI characterization.
2. **Second client reuses the decision**: one test drives the same request through `hosted` (socket client in `internal/hosted/client`) and directly, and asserts identical persisted history. This is the check the guide asks for during integration.
3. **Grant (F3)**: a table test on the single type covering the tools per level, `Allows` ordering, and child ceiling. A remote ceiling test that uses it.
4. **Automation (F4)**: `Schedule` duplicate, conflicting resend, concurrent accept, and recovery of an abandoned run when the runtime opens, without the CLI.
5. **Model binding (F5)**: continuation keeps the bound model despite a config-file model. A CLI or environment model mismatch is refused. A handoff may switch.
6. **Typed reads (F2)**: a conversation whose prompt contains `user: ` and `assistant [` round-trips through the typed API. This is the case the ADE parser admits it gets wrong.

## Post-audit update

`daily-config` at `aeafc5c` moved the F5 precedence decision to `internal/config.Effective.KeepModel`. The CLI still retrieves the binding and coordinates admission. Verify that path through the headless runtime when integrating.

## Suggested order

1. Land the F1 extraction in the ongoing refactor, together with the F3 grant type and the F6 path resolution. All three touch the same files, and every branch depends on them.
2. Rebase the `daily-*` worktrees onto it. Their `cmd` edits then become fields on the request.
3. Merge `daily-jobs` as is, then `m34-automation` after F4.
4. Add an in-process `Transport` for the terminal (`daily-switch` builds on the terminal; integrate the independent `terminal-stop` fix separately). Retire `--live-follow-up` as a CLI-only flag.
5. Extend `hosted` with the typed reads, then move the ADE to the socket. `m42-remote` wraps that same socket.
6. Resolve F7 (package rename, migration renumbering) on each merge.

Top next action: make the run entry point extracted from `savedInvocation` and `accept` the boundary of the current refactor, and require test 2 before merging any client branch.
