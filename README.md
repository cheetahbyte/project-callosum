# Project Callosum

One product, one repository, one roadmap. Callosum brings together the lessons of Axon, Cortex and Crumble. Development is private and focused on Leonhard’s own work. Licensing and wider distribution are undecided.

## Getting started

With Go 1.27 or newer, run these from the repository root:

```sh
go build ./cmd/callosum
./callosum --help
go test ./...
```

To send a prompt, set `SOMA_URL` to your Soma endpoint (HTTPS except on loopback), `SOMA_UPSTREAM` and `SOMA_MODEL` to your target, and provide your existing credential through the `SOMA_TOKEN` environment variable, not a command-line flag.

```sh
./callosum 'prompt'
```

An ordinary prompt streams a response without tools and saves the conversation. Copy the ID printed to stderr as `conversation=...` (use only the value after `=`). From the same workspace directory, list saved conversations or show one without contacting Soma or providing credentials:

```sh
./callosum resume
./callosum resume "$id"
```

Replace `"$id"` with the conversation ID, or set `id` to that value. To send a follow-up, use the same workspace and Soma target (endpoint, upstream, and model):

```sh
./callosum resume "$id" 'follow-up prompt'
```

Continuing starts a new run with every earlier turn as context. Non-completed turns carry a Callosum ending note. A fresh tool flag can grant access for the new run only, for example `./callosum --read-only resume "$id" 'follow-up prompt'`. Earlier grants are never restored. Listing and inspection reject tool flags.

Durable work flags apply to a new prompt, a follow-up or a handoff (below):

- `--retain-context` saves the run's replies, tool arguments and results in the transcript so a later continuation can send them again. Without it, earlier calls are represented by a safe summary. Operational history never stores those payloads.
- `--request-id ID` deduplicates a resend of the same target and prompt. The CLI reports the original run without sending anything; it exits 0 if that run completed, 1 otherwise. A different target or prompt with the same ID is rejected. The default ID is random.
- `--max-context-bytes N` caps rebuilt context, including the new prompt and any labeled project guidance (1–262144 bytes, default 262144). Oversize input is refused before a run is accepted or a request is sent. Nothing is ever cut, compacted or summarized to fit.

To see how close a conversation is to that cap, without contacting Soma or providing credentials:

```sh
./callosum resume --context "$id"
```

It prints `context_bytes=` (what a continuation sends for the earlier turns), `limit=` (`--max-context-bytes` if given) and `headroom=` (the largest prompt that still fits without project guidance), then one line per turn with its outcome, bytes, `mode=retained` or `mode=summary`, and its number of calls with an unknown effect. It shows no prompt, answer or payload text.

When a conversation no longer fits, or you want to start afresh from where it ended, hand it off to a new conversation:

```sh
./callosum handoff "$id" 'next prompt'
```

The new conversation's first request is a handoff record of `"$id"`, then the prompt. The record quotes every earlier prompt and delivered steering message, lists each turn's safe tool record (tool, state, changed path or exit code, and the unknown-effect warning) and quotes the latest answer. It omits other answers, tool arguments, tool results and file contents, even for runs saved with `--retain-context`, and says so. It is stored with the new run, so continuing the new conversation sends the same record again. Callosum checks the record, prompt and any labeled project guidance against `--max-context-bytes` and refuses, with the size of each part, rather than cut anything. The earlier conversation is left as it was and can still be continued. A handoff is refused while that conversation is working or runs it delegated have not settled. It takes the durable work flags, and the new run has only the tool flag given on that command line. stderr shows `handoff_of=`, and `history RUN_ID` shows `handoff_of=` for the new conversation's runs.

Prompts and answers are stored locally as plaintext in a SQLite database until explicitly removed, under the absolute directory `CALLOSUM_HOME` (default `~/.callosum`). Avoid saving sensitive prompts or replies. Use `--ephemeral` to skip local history; it rejects the three flags above. Soma and the upstream provider may still retain data.

```sh
./callosum --ephemeral 'prompt'
# The timeout defaults to 30m; set it explicitly with --timeout:
./callosum --ephemeral --timeout 5m 'prompt'
```

A tool-enabled run you start makes at most 32 model requests and 64 tool calls; change that with `--max-requests N` (1–64) and `--max-calls N` (1–256). A run that needs to exceed either limit fails with the limit named, before starting the batch. `--timeout` bounds the run and everything it delegates. With `--allow-native`, a command runs in the foreground for up to its `timeout_seconds` (default 30, at most 1800) and never past `--timeout`; while it runs, stderr shows `phase=running elapsed=...` every 30 s, then the actual exit status. Long output keeps its start and end. Interrupting stops the command but does not undo its effects. Nothing runs in the background. See [run budgets and long checks](docs/specs/0026-run-budgets-and-long-checks.md) for every limit.

Tool modes (`--read-only`, `--allow-write`, and `--allow-native`) grant access for one run. Without `--ephemeral`, the run also saves a work history: model requests with reported usage, tool operations with their authority decision and outcome, changed paths, and SHA-256 digests and sizes of changed files. It stores no tool arguments, file contents, shell commands or output. Each run prints `run=...` on stderr. Inspect a run, or the runs that changed a file in this workspace, without contacting Soma:

```sh
./callosum history "$run"
./callosum history --path README.md
```

Before accepting a durable prompt, Callosum reports newly recovered runs as `interrupted` or `stopped` (if cancellation was accepted). An operation with `effect=unknown` may have taken effect; verify before retrying. Recovery never reruns, retries or resumes anything.

While a durable run is working, ask its agent an unrelated text-only question from another terminal in the same workspace, with the same Soma settings:

```sh
./callosum ask "$run" 'question'
```

The answer is a separate run in a new conversation, attributed to the same agent and shown as `side_of=` in `history`. It sends only the question, offers no tools whatever the running work was granted, and neither waits for nor changes that work. Callosum refuses to ask a run that finished or whose process is gone. `ask` accepts `--request-id` and `--timeout` only. Interrupting it cancels just the answer.

An ordinary `resume "$conversation" 'message'` while that conversation's run is live is a contextual follow-up, never a correction. It is answered the same way, as a separate tool-less run (`side_kind=follow_up`), but the model also receives a bounded snapshot of the live work as committed at acceptance: earlier turns, the objective, steering and progress metadata. The snapshot holds no tool arguments, results, file contents, command output or live reply text. Tool and retention flags are refused while the run is live.

To correct the live work, steer it explicitly:

```sh
./callosum steer "$run" 'use the staging config instead'
```

`steer` records the message without contacting a model and reports what is in flight (`in_flight=request`, `operation:...` or `none`). The run sends pending steering, in order, with its next model request. A tool call from a reply that predates pending steering is not started, and such a final reply cannot complete the run; a request or tool already in flight finishes first. Steering never changes grants, model or limits. If the run ends first, its pending steering stays `undelivered` and is never sent. `history RUN_ID` lists steering states; `resume ID` shows the messages.

`history RUN_ID` shows derived call states (`confirmed`, `unknown`, `not_started`, `refused`), `live=`, `follows=` (the previous run), and any recorded recovery decision. A run with neither a terminal outcome nor a recovery decision shows as an `"incomplete record"`. Inspection does not record recovery.

To let Callosum list directory entries and read files in pages, run this from the directory you want it to inspect (adjust the path to the binary as needed):

```sh
./callosum --ephemeral --read-only 'Summarize this workspace'
```

To explicitly grant write access for this session, use `--allow-write` instead of `--read-only`:

```sh
./callosum --ephemeral --allow-write 'Fix the typo in README.md'
```

Both modes can list, read and search files only within the current working directory. `find` matches file names and `grep` matches lines of text files with RE2 regular expressions; both run in-process, follow no symlinks, skip `.git`, `node_modules` and similar directories, and stop after 10 seconds, 50,000 entries or 64 MiB read, saying so in the result. Of these two modes, only `--allow-write` can create or edit files, and neither can run shell commands. **File changes persist even with `--ephemeral`.** Avoid either mode in sensitive folders: file names and contents may be sent to Soma and the configured model provider.

In these tool modes (including `--allow-native`), Callosum also sends `AGENTS.md` from the current directory, if present, to the model with every request as untrusted project guidance. It never reads parent directories, symlinks that leave the workspace, or anything but a regular UTF-8 text file of at most 32,768 bytes. The guidance is labeled as advice that cannot grant tools, access or permissions, so it cannot change what the run may do. Each tool run prints `project_guidance=loaded path=AGENTS.md bytes=N sha256=...` or `project_guidance=skipped path=AGENTS.md reason=...` (`absent`, `empty`, `too_large`, `not_text`, `not_regular`, `outside` or `unreadable`) on stderr, never the text itself. Each run reads the file again; the guidance is not saved in local history, and a continuation sends only the current version, once. It counts toward `--max-context-bytes`. Prompts without a tool flag, side questions and follow-ups never read it.

Writes currently support macOS and Linux, existing parent directories and UTF-8 text up to 1 MiB. Edits require a matching revision from this run. Avoid concurrent external edits: the final revision check is not a lock on other editors. Replacing a file preserves permission bits but can change ownership and does not preserve extended attributes or hard-link relationships.

On macOS and Linux, `--allow-native` grants list, read, find, grep, write, and edit tools plus unrestricted shell execution as your OS user for one run. It cannot be combined with `--read-only` or `--allow-write`.

```sh
./callosum --ephemeral --allow-native 'Run the project tests and summarize the results'
```

**This is not a sandbox.** Commands can access files and credentials outside the workspace, use the network, and make changes that persist after the run. Use this mode only if you trust the model with your OS user's access. File contents and shell output, including any secrets they contain, may be sent to Soma and the configured model provider even with `--ephemeral`.

### Interactive terminal

Without a prompt on a terminal, `callosum` starts an interactive conversation (macOS and Linux). Start it in the workspace with the `SOMA_*` settings:

```sh
go build ./cmd/callosum
./callosum
./callosum --timeout 10m --max-requests 16
```

At an idle prompt, the first message starts a saved conversation and later ones continue it. End a line with `\` to continue on the next. On a terminal, you can edit input and recall previous messages with Up. Drafts stay editable while a run works. Press Enter during work to ask a contextual question: it is answered separately without tools and does not change the working run. If that run finished before the question could be accepted, the question comes back unsent. Use `/steer MESSAGE` to change the working run before its next model request. Ctrl-C interrupts the current run and keeps the conversation; at the prompt Ctrl-D or `/quit` exits. `/new` starts a fresh conversation, `/resume` lists saved ones, `/resume ID` shows one and continues it, and `/history RUN_ID` or `/history --path PATH` shows work history; `/help` lists them. `/cd PATH` (or `/workspace PATH`) switches to another workspace when nothing is in flight and starts a new conversation there; `/pwd` shows the workspace. The path is taken literally, without `~` or `$` expansion, and an invalid one leaves the workspace unchanged. If the workspace path comes to name another directory (replaced, retargeted or removed), turns, `/resume` and `/history` there are refused until `/cd` chooses it again. The session has no permission model: it takes no tool flag (`--read-only`, `--allow-write` and `--allow-native` are a usage error) and shows no access mode. **Transitional limitation:** Callosum is moving to trusting agents by default, but the runtime still offers tools only with an explicit grant and the session asks for none, so for now every terminal turn runs without tools; use a one-shot prompt with a tool flag for tool work. See [the interactive terminal](docs/specs/0020-terminal.md#transitional-limitation-turns-run-without-tools). `--max-requests N`, `--max-calls N` and `--timeout D` bound each ordinary turn as they bound a prompt, are shown in the banner, and never apply to side questions or `/steer`. `--resume ID` starts in a saved conversation. The session takes no other flags. Every turn is an ordinary saved run, performed by the runtime in the session's own process: no `callosum` process is started per turn, and an interrupted run is waited for, never killed. With stdin or stdout not a terminal, `callosum` without a prompt prints usage as before; `--interactive` starts the session anyway and, with stdin not a terminal, reads one prompt per line until EOF.

The sections below describe the target architecture, not shipped features.

[Roadmap](docs/roadmap.md) · [Specifications](docs/specs/README.md) · [Engineering guide](docs/engineering.md)

## Product commitments

- **Observability is a core product principle.** For any run, a user should be able to tell what initiated it, what is happening or blocking progress, what changed, and what remains uncertain. This must work locally without an external monitoring service.

- **Local and hosted capability parity.** A personal assistant can run entirely on a Mac. Hosting changes availability and resources, not which features are allowed. See [deployment parity](docs/adr/0001-deployment-parity.md).
- **Standalone use.** With model access configured, a single executable supports local coding without a daemon, external database, container runtime or Callosum account.
- **Self-hosting.** Persistent agents, remote access, automation and isolated computers must work without a Callosum-operated service. Personal use is the default. Multi-user hosting is optional, not a launch requirement.
- **Independent agent characteristics.** Lifetime, identity, initiative, responsibility, memory, environment, location and authority can vary independently where feasible. Persistent agents need neither dedicated computers nor elevated permissions. These are design dimensions, not eight mandatory settings.

## Runtime and deployment

The headless runtime is an embeddable Go library. A client can call it directly or connect to a separately hosted runtime. All backend capabilities are available without an interactive terminal or graphical interface.

Ship the terminal, standalone and persistent runtime modes, client connection and remote computer support in one Go executable. Native apps may ship separately. Default to standalone use; start a persistent background runtime only when requested.

Several authorized clients can observe and direct the same live work. A client can connect to several independent runtimes at once. Connecting does not automatically synchronize conversations, credentials, agents or files between runtimes. See [execution ownership](docs/adr/0003-execution-ownership.md).

Computers exist independently of agents and projects. One execution can act on several authorized computers. A lightweight process can expose a remote computer’s capabilities without hosting an agent loop, model credentials, conversation storage or scheduling there.

## Communication and synchronization

All clients and integrations use one application interface with the same validation, authorization and lifecycle rules. Use direct Go calls when embedded, Unix domain sockets for local IPC, HTTP with JSON for network commands and queries, and WebSockets for live interaction. Stream large files separately. Maintain machine-readable contracts for generating client types and validators.

Clients select authorized subscriptions and resume retained activity by cursor. Supply a fresh snapshot when replay is unavailable. Persist meaningful outcomes, not every streaming fragment or progress update. Allow permitted cached inspection while disconnected, without initially queuing offline mutations or synchronizing independent runtimes.

Use request IDs to deduplicate mutating commands and return the existing outcome on retry. Check expected revisions for state-dependent actions such as approvals, not ordinary independent messages. Request deduplication does not guarantee exactly-once external effects.

Remote computers use persistent, authenticated, bidirectional connections with a distinct protocol for capability registration, operations, progress, cancellation and outcomes.

## Computers and capabilities

Local machines, remote hosts, containers and VMs expose the capabilities they actually provide. Authorized local work can use files and processes directly without virtualization. Computer lifetimes are independent of agents: support external machines and, over time, provisioning, suspending, resuming and destroying managed environments.

A directory on a computer is enough to start a workspace. Tooling, environment settings and instructions can enrich it without mandatory configuration. Use [Git worktrees for isolated checkouts](docs/adr/0007-git-worktrees.md).

Support direct connections and outbound connections from remote computers to the runtime. When a computer disconnects, a run can wait, notify, fail or continue independent work. Never silently substitute another computer or assume an interrupted action had no effect. Human observation and takeover are desirable, not required.

Allow concurrent readers but only one Callosum-controlled writer per mutable workspace. Use separate Git worktrees for parallel edits and detect changes made outside Callosum.

Capabilities can come from computers, the runtime or external services. Agents can discover them on demand; discovery does not grant authorization. Browser automation, screenshots, accessibility trees and graphical application control are first-class computer capabilities where available.

Code Mode is a priority: let models compose permitted operations in a small program and filter results before returning them to model context. Keep ordinary tools available. Language and isolation choices remain open.

## Work and communication

Every agent has a distinct internal identity for attribution, even if unnamed and temporary. This requires neither a saved profile nor a permanent record. An agent can be idle or pursue several executions concurrently. Each agentic execution has exactly one responsible agent and one owning runtime.

A conversation can start, redirect or report on work. In a terminal, a prompt and its execution can feel like one interaction: the user need not create or select either separately. Start with one human and one agent without assuming those are the only possible participants. Group interaction is deferred.

A directory can stand in for a project in everyday use. A project can also span repositories, notes and workspaces. Neither an agent nor a workspace requires a project.

Keep conversation history, retained memory and the context of a particular model request distinct. Avoid an overarching session unless a concrete need emerges.

Agents can [arrange deterministic work](docs/adr/0004-deterministic-automation.md). For example, an agent can schedule a backup, but the runtime runs the specified command when due without asking a model to interpret it again. The same applies to webhook actions. A trigger can also explicitly request agent judgment. Deterministic runs and agentic executions [share a lifecycle](docs/adr/0006-run-lifecycle.md).

## Execution architecture

An execution uses a model and tool loop without mandatory planning or supervision. Select the model per execution, using the profile default when appropriate. The runtime can parallelize independent tool calls when safe, not merely because the model requested them together.

Route messages using explicit targets and deterministic controls first. Distinguish corrections, independent work, progress questions, stops and conversation. Use model interpretation when needed and clarify consequential ambiguity. Steering revises the objective; a result based on an outdated objective cannot silently complete the revised work.

Order changes to shared state without blocking independent work when one execution waits. Delegation creates a separate execution linked to its parent, with its own progress, cancellation, permissions, accounting and context. The runtime automatically notifies the direct parent when a child finishes. Parents have no wait or polling operation; they can retrieve delivered results without blocking.

The runtime enforces configurable limits where measurable, including cost, elapsed time, model requests, concurrency, delegation depth and resource use.

## Context and work history

Build model context independently for each execution. Experiment with agent-directed checkpoints and recall alongside automatic context management before enabling them by default. [Context selection cannot rewrite history](docs/adr/0005-connected-work-history.md).

Preserve links between instructions, executions, model requests, tool operations, workspace changes and results from the start. Plan for fine-grained history alongside Git, initially covering changes made through Callosum. Later, support inspecting and restoring intermediate workspace states and branching from a conversation snapshot with its relevant context and matching workspace state where available.

Use [experiments](experiments/README.md) to test uncertain designs. Background: [context editing](docs/research/context-editing.md) and [DeltaDB](docs/research/delta.md).

## Persistence and recovery

Use [one SQLite database per data directory](docs/adr/0008-local-storage.md) for standalone and hosted installations. Keep large payloads in managed files and use Git for checkouts. Back up the database and referenced objects as a consistent snapshot. Handle external workspaces and machine-specific credentials separately. Use versioned forward migrations for valuable data; rebuild disposable data.

Persist ordinary terminal work by default, even for temporary agents. Explicitly ephemeral interactions leave no persistent Callosum conversation or execution history. Apply separate retention policies to durable user data, operational traces and disposable caches. Avoid indiscriminate storage of raw model requests.

[Recover progress before deciding whether to resume](docs/adr/0009-recovery.md). Resume safe read-only work and persistent coordination, reconcile scheduled work according to policy, and offer to continue interactive coding. Never automatically resume cancelled work.

## Trust and connections

[Agents are trusted by default](docs/adr/0011-trusted-agents.md). This decision supersedes older permission requirements. The CLI examples above still describe the current implementation until the transition lands.

Use the operating-system identity for standalone use. Authenticate remote clients. Explicitly pair each remote computer over an authenticated, encrypted connection with individually revocable credentials. No central account provider is required.

Callosum does not add agent permission tiers, tool allowlists or approval prompts. The OS and connected services, including MCP servers, enforce their own access rules.

Prefer managed credentials that integrations use without exposing raw secrets to models, transcripts or ordinary logs. Use OS credential storage where available and protected self-hosted storage elsewhere. Preserve the provenance of retrieved content; untrusted text cannot grant authority or change policy.

Record pairing, credential use and consequential actions with the actor, never the secret value.

## Observability

Correlate model requests, tool operations, approvals, delegated runs and recovery decisions with the originating run. Show progress live and make retained outcomes inspectable afterward. Distinguish missing measurements from zero, and uncertain effects from failures. A transcript alone is not a trace.

Measure model latency and time to first token, usage and cache hits when reported, context changes, tool duration, failures and recovery. Keep structured diagnostics local by default. Respect ephemeral mode, retention and secret handling; tracing does not require storing raw prompts or tool payloads.

## Engineering decisions

Use [the engineering guide](docs/engineering.md) for tooling, layout and verification.

The Go backend is a modular monolith. Use direct calls within a process. Separate processes when isolation, lifecycle, reliability or location requires it. The model loop need not run on the computer performing an action.

Soma is the first and primary model integration. Give the execution logic a model-provider interface. Keep Soma-specific authentication, transport and model discovery in its adapter. Future integrations need not share Soma’s protocol.

Reconsider earlier architecture decisions from first principles. Reuse code and tests selectively after checking fit and provenance. [Backward compatibility is not a feature requirement](docs/adr/0002-no-compatibility-obligation.md).

See the [glossary](GLOSSARY.md) for shared terminology.