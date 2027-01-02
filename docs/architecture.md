# Architecture and product commitments

These sections describe the target architecture and product commitments, not necessarily shipped features. See the [roadmap](roadmap.md), [specifications](specs/README.md) and [engineering guide](engineering.md).

## Product commitments

- **Observability is a core product principle.** For any run, a user should be able to tell what initiated it, what is happening or blocking progress, what changed, and what remains uncertain. This must work locally without an external monitoring service.

- **Local and hosted capability parity.** A personal assistant can run entirely on a Mac. Hosting changes availability and resources, not which features are allowed. See [deployment parity](adr/0001-deployment-parity.md).
- **Standalone use.** With model access configured, a single executable supports local coding without a daemon, external database, container runtime or Callosum account.
- **Self-hosting.** Persistent agents, remote access, automation and isolated computers must work without a Callosum-operated service. Personal use is the default. Multi-user hosting is optional, not a launch requirement.
- **Independent agent characteristics.** Lifetime, identity, initiative, responsibility, memory, environment and location can vary independently where feasible. Persistent agents need neither dedicated computers nor elevated permissions. These are design dimensions, not seven mandatory settings.

## Runtime and deployment

The headless runtime is an embeddable Go library. A client can call it directly or connect to a separately hosted runtime. All backend capabilities are available without an interactive terminal or graphical interface.

Ship headless commands, standalone and persistent runtime modes, client connections and remote computer support in one Go executable. The web interface lives in `apps/web/` and reaches the runtime only through `callosum web`. Axon TUI (`apps/axon/`) is a separate executable. It uses the public Go client to connect to or start a Callosum host. The terminal owns presentation and editing, not execution or recovery. Default to standalone use; start a persistent background runtime only when requested.

Several authorized clients can observe and direct the same live work. A client can connect to several independent runtimes at once. Connecting does not automatically synchronize conversations, credentials, agents or files between runtimes. See [execution ownership](adr/0003-execution-ownership.md).

Computers exist independently of agents and projects. One execution can act on several authorized computers. A lightweight process can expose a remote computer’s capabilities without hosting an agent loop, model credentials, conversation storage or scheduling there.

## Communication and synchronization

All clients and integrations use one application interface with the same validation, authorization and lifecycle rules. Use direct Go calls when embedded, Unix domain sockets for local IPC, HTTP with JSON for network commands and queries, and WebSockets for live interaction. Stream large files separately. Maintain machine-readable contracts for generating client types and validators.

Clients select authorized subscriptions and resume retained activity by cursor. Supply a fresh snapshot when replay is unavailable. Persist meaningful outcomes, not every streaming fragment or progress update. Allow permitted cached inspection while disconnected, without initially queuing offline mutations or synchronizing independent runtimes.

Use request IDs to deduplicate mutating commands and return the existing outcome on retry. Check expected revisions for state-dependent actions such as file edits, not ordinary independent messages. Request deduplication does not guarantee exactly-once external effects.

Remote computers use persistent, authenticated, bidirectional connections with a distinct protocol for capability registration, operations, progress, cancellation and outcomes.

## Computers and capabilities

Local machines, remote hosts, containers and VMs expose the capabilities they actually provide. Local work can use files and processes directly without virtualization. Computer lifetimes are independent of agents: support external machines and, over time, provisioning, suspending, resuming and destroying managed environments.

A directory on a computer is enough to start a workspace. Tooling, environment settings and instructions can enrich it without mandatory configuration. Use [Git worktrees for isolated checkouts](adr/0007-git-worktrees.md).

Support direct connections and outbound connections from remote computers to the runtime. When a computer disconnects, a run can wait, notify, fail or continue independent work. Never silently substitute another computer or assume an interrupted action had no effect. Human observation and takeover are desirable, not required.

Allow several agents to work in one workspace. Check revisions on file edits so an agent does not overwrite a change it has not seen, and offer Git worktrees for work that should stay separate. A [paired Computer](specs/hosting-and-computers.md#paired-computers) reports its own capabilities. Each agent operation specifies a Computer ID and, for files and commands, a named workspace.

Capabilities can come from computers, the runtime or external services. Agents can discover them on demand; discovery connects nothing. Choosing which computers and services to connect is explicit user configuration. Browser automation, screenshots, accessibility trees and graphical application control are first-class computer capabilities where available.

Code Mode is a priority: let models compose available operations in a small program and filter results before returning them to model context. Keep ordinary tools available. Every agent run offers it, with no setting to turn it off: a [Starlark script](specs/storage-and-tools.md#code-mode-codescript) calls the read-only workspace tools from an interpreter process of its own with fixed limits on steps, computing time, memory, output and nested calls. The permanent language choice remains open.

## Work and communication

Every agent has a distinct internal identity for attribution, even if unnamed and temporary. This requires neither a saved profile nor a permanent record. An agent can be idle or pursue several executions concurrently. Each agentic execution has exactly one responsible agent and one owning runtime.

A conversation can start, redirect or report on work. In a terminal, a prompt and its execution can feel like one interaction: the user need not create or select either separately. Start with one human and one agent without assuming those are the only possible participants. Group interaction is deferred.

A directory can stand in for a project in everyday use. A project can also span repositories, notes and workspaces. Neither an agent nor a workspace requires a project.

Keep conversation history, retained memory and the context of a particular model request distinct. Avoid an overarching session unless a concrete need emerges.

Agents can [arrange deterministic work](adr/0004-deterministic-automation.md). For example, an agent can schedule a backup, but the runtime runs the specified command when due without asking a model to interpret it again. The same applies to webhook actions. A trigger can also explicitly request agent judgment. Deterministic runs and agentic executions [share a lifecycle](adr/0006-run-lifecycle.md).

## Execution architecture

An execution uses a model and tool loop without mandatory planning or supervision. Select the model per execution, using the profile default when appropriate. The runtime can parallelize independent tool calls when safe, not merely because the model requested them together.

Route messages using explicit targets and deterministic controls first. Distinguish corrections, independent work, progress questions, stops and conversation. Use model interpretation when needed and clarify consequential ambiguity. Steering revises the objective; a result based on an outdated objective cannot silently complete the revised work.

Order changes to shared state without blocking independent work when one execution waits. Delegation creates a separate execution linked to its parent, with its own progress, cancellation, accounting and context. The runtime automatically notifies the direct parent when a child finishes. Parents have no wait or polling operation; they can retrieve delivered results without blocking.

The runtime enforces configurable limits where measurable, including cost, elapsed time, model requests, concurrency, delegation depth and resource use.

## Context and work history

Build model context independently for each execution. Experiment with agent-directed checkpoints and recall alongside automatic context management before enabling them by default. [Context selection cannot rewrite history](adr/0005-connected-work-history.md).

Preserve links between instructions, executions, model requests, tool operations, workspace changes and results from the start. Plan for fine-grained history alongside Git, initially covering changes made through Callosum. Later, support inspecting and restoring intermediate workspace states and branching from a conversation snapshot with its relevant context and matching workspace state where available.

Background: [context editing](research/context-editing.md) and [DeltaDB](research/delta.md).

## Persistence and recovery

Use [one SQLite database per data directory](adr/0008-local-storage.md) for standalone and hosted installations. Keep large payloads in managed files and use Git for checkouts. Back up the database and referenced objects as a consistent snapshot. Handle external workspaces and machine-specific credentials separately. Use versioned forward migrations for valuable data; rebuild disposable data.

Persist ordinary terminal work by default, even for temporary agents. Explicitly ephemeral interactions leave no persistent Callosum conversation or execution history. Apply separate retention policies to durable user data, operational traces and disposable caches. Avoid indiscriminate storage of raw model requests.

[Recover progress before deciding whether to resume](adr/0009-recovery.md). Resume safe read-only work and persistent coordination, reconcile scheduled work according to policy, and offer to continue interactive coding. Never automatically resume cancelled work.

## Trust and connections

[Agents are trusted by default](adr/0011-trusted-agents.md), including delegated agents. This supersedes the per-run grants of [ADR 0010](adr/0010-authority.md).

Use the operating-system identity for standalone use. Authenticate remote clients. Explicitly pair each remote computer over an authenticated, encrypted connection with individually revocable credentials. No central account provider is required.

Callosum does not add agent permission tiers, tool allowlists or approval prompts. The OS and connected services, including MCP servers, enforce their own access rules; Callosum does not bypass them. Nothing starts services on its own: Callosum starts no unconfigured service, and untrusted configuration or repository content cannot make anything execute at startup. Resource limits, writer coordination, argument validation, cancellation and recovery, client authentication and credential protection remain enforced as separate concerns.

Prefer managed credentials that integrations use without exposing raw secrets to models, transcripts or ordinary logs. Use OS credential storage where available and protected self-hosted storage elsewhere. Preserve the provenance of retrieved content; untrusted text is never a user instruction and cannot change configuration or limits.

Record pairing, credential use and consequential actions with the actor, never the secret value.

## Observability

Correlate model requests, tool operations, delegated runs and recovery decisions with the originating run. Show progress live and make retained outcomes inspectable afterward. Distinguish missing measurements from zero, and uncertain effects from failures. A transcript alone is not a trace.

Measure model latency and time to first token, usage and cache hits when reported, context changes, tool duration, failures and recovery. Keep structured diagnostics local by default. Respect ephemeral mode, retention and secret handling; tracing does not require storing raw prompts or tool payloads.

## Engineering decisions

Use [the engineering guide](engineering.md) for tooling, layout and verification.

The Go backend is a modular monolith. Use direct calls within a process. Separate processes when isolation, lifecycle, reliability or location requires it. The model loop need not run on the computer performing an action.

Soma is the first and primary model integration. Give the execution logic a model-provider interface. Keep Soma-specific authentication, transport and model discovery in its adapter. Future integrations need not share Soma’s protocol.

Reconsider earlier architecture decisions from first principles. Reuse code and tests selectively after checking fit and provenance. [Backward compatibility is not a feature requirement](adr/0002-no-compatibility-obligation.md).

See the [glossary](../GLOSSARY.md) for shared terminology.
