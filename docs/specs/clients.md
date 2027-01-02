# Clients: Terminal, Web & Cross-Runtime Workflows

Covers the one-shot CLI, the Axon terminal client, the web interface, and proposed cross-runtime review and continuation workflows. Earlier native desktop, iPhone, and legacy interactive terminal specs were retired with those apps.

---

## One-Shot CLI (`callosum`)

- Runs one prompt and exits; designed for scripts and pipes.
- `callosum --help` works offline without credentials or application data. Usage errors print to stderr and exit 2 without echoing input.
- Every prompt (durable or `--ephemeral`) is an agent run with all local tools in the current directory (shared with any other runs there). Removed grant flags (`--read-only`, `--allow-write`, `--allow-native`) are usage errors.
- **Streams & sanitization.** Answer text streams to stdout without duplication on completion; progress, run ID, and failures go to stderr. When writing to a terminal, control characters (other than newline and tab) in model, tool, and saved text render in caret notation (`ESC` as `^[`) so untrusted text cannot control the terminal; pipes and files receive exact bytes.
- **Interrupts.** Ctrl-C cancels through the runtime, stops admitting work, and exits 130 after settlement without claiming rollback. Success exits 0; provider/runtime failures exit nonzero leaving partial text visible.

---

## Axon Terminal

### Axon Cutover *(Accepted)*

- `axon` opens the Callosum terminal in the current workspace (`--callosum` remains an alias) and resumes Callosum history exclusively.
- If the Callosum host cannot start, explain the failure rather than falling back to the removed native engine. Keep normal editing, progress, cancellation, and detach behavior.
- Homebrew formulas support installing Callosum standalone or installing Axon together with Callosum from the same tap.

### Axon TUI Slash Commands *(Proposed)*

Restore the eight remaining interactive commands through the Callosum SDK/runtime boundary (preserving names, keybindings, and drafts on failure/cancellation):

| Command | Behavior |
| --- | --- |
| `/context`, `/tasks` | Inspect real runtime context headroom and active tasks/jobs |
| `/scoped` | Filter the conversation picker to the current workspace |
| `/cd` | Switch workspace without moving conversation history |
| `/ro` | Start a read-only turn using runtime restrictions |
| `/btw` | Ask a side question without redirecting active work |
| `/compact` | Run an explicit context checkpoint while preserving recoverable history |
| `/handoff` | Continue in a fresh conversation from a handoff record |

---

## Web Interface

- First slice of M9 ([#20](https://github.com/cheetahbyte/project-callosum/issues/20)): browser view over the `callosum web` [loopback API](../web-api.md) with address and origin checks, and no token. Local attachment paths are stripped.
- **Streaming & resilience.** Event stream is NDJSON with host frames/cursors, always starting with a snapshot (including on reconnect). Closing the page never cancels work; reconnecting starts nothing. Runs outside any host show their saved state and say that they run elsewhere. When unreachable, the UI retains its last view, indicates the disconnect, and retries.
- **One interface for every project.** One `callosum web` covers a data directory. It reads saved conversations directly, finds the host that owns a live run, and never starts a host to read.
- **Sending.** Send, steer, stop, answer questions, and start a chat in any listed project. Chats can share a folder; registered projects also offer a new worktree. Sending starts the project's host if needed; a failed start sends nothing and says why. Text stays in the field until the host accepts it. An unconfirmed message is shown as unconfirmed and never resent automatically; sending the same text again reuses its request ID. Assistants, model choice, and queued messages are not available yet.
- **Existing assistants ([#20](https://github.com/cheetahbyte/project-callosum/issues/20), accepted).** List runtime assistants in the existing sidebar and open their one persistent main conversation, including an empty first chat. Send through the same local hosted assistant path as desktop/CLI; reuse an owning host when discoverable and otherwise launch a data-directory host only on send. Poll saved main-chat/project-work activity and questions, stream owned main replies, and show project-work links and proactive reports across reloads. Ordinary run steering/cancellation and durable question answers reuse the owner APIs. Uncertain sends retain drafts and reuse their request ID only on explicit retry. No assistant management, remote access, model selection, or layout redesign. Memory and exact runtime avatar silhouettes are not exposed in this slice; neutral avatars replace unknown mock IDs.
- **Assistant acceptance checks.** `go test ./internal/hosted -run 'TestBrowser.*Assistant|TestBrowserSteersAndCancelsDesktop'`, direct runtime tests `TestAssistantChatStartsWorkInTwoProjectsAndReportsEachBack` and `TestAssistantChatKeepsTalkingWhileWorkRunsAndReportsOnce`, and `bun run test` in `apps/web` cover desktop/browser continuation, empty reads without dispatch, launch refusal/retry, receipt replay, reconnect, questions, controls, linked work, and automatic saved reports. Hostless project work and proactive report turns remain saved-state observations where the existing host does not publish an owned event stream.
- **Grouping & limits.** Lists the newest 100 conversations grouped by project identity, so checkouts of one repository stay together and same-named projects stay apart and show their parent folder (falling back to Chats when the project is unknown). Shows changed paths and per-tool counts; diffs, command text, and inline steering positions are not yet exposed.

---

## Cross-Runtime Review & Continuation *(Proposed)*

- Extends [chat destinations](hosting-and-computers.md#chat-destination-selection) across local and paired runtimes so a user can start work directly or via an assistant, close their laptop when work runs independently, and return to review, answer questions, and continue in the exact original checkout.
- **Destination & defaults.** Projects remember an explicitly chosen runtime and workspace (with per-chat overrides) and show any dependence on the local machine before sending. Saved conversations retain their own effective Soma upstream, model, and effort until explicitly changed.
- **Navigation & Today.** Switching conversations preserves draft, caret, reading position, and scroll-follow state. Recents, Today, links, and notifications reference the same owner, conversation, and run; Today merges independently authorized sources, distinguishes unavailable/stale from empty, and resolves interactive decisions once at their owner.
- **Diff review & feedback.** Shows bounded uncommitted changes from the exact checkout that received edits (with source, revision, and truncation). Line comments preserve side and real file line, validate that selected content still matches before delivery, and keep unsent drafts on refusal.
- **Assistant routing.** Feedback on assistant-started coding sessions routes back to the responsible assistant with that session identified; settlement delivers proactive reports to main chat without reminders. Never migrates work on disconnect or replays uncertain starts.
