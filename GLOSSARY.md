# Project Callosum

Callosum supports both temporary assistance and ongoing work across computers.

## Language

### Actors and work

**Agent**:
A distinct actor that pursues objectives by choosing and taking actions. It may be unnamed, idle or engaged in several concurrent **Executions**.
_Avoid_: Bot, session

**Assistant**:
A persistent, named **Agent** with its own **Memory**, **Responsibilities** and one main **Conversation**. It is assigned to zero or more **Projects**; that assignment, not a separate kind, makes it a personal assistant, a specialist or a coordinator.
_Avoid_: Project agent, general assistant, bot

**Main conversation**:
An **Assistant**'s one persistent **Conversation** with the user, outside any **Project**. From it the assistant starts work in its assigned projects and reports their outcomes back.
_Avoid_: Project agent chat, session

**Assignment**:
Independent work given to an **Assistant** in one of its **Projects**, carried out in a new **Conversation** of that project.
_Avoid_: Task, trigger

**Takeover**:
A change of the **Assistant** responsible for the next step of a **Conversation**. Earlier **Executions** keep their responsible **Agent**, and an active one is never taken over.
_Avoid_: Transfer, adoption, handoff

**Profile**:
Reusable preferences and instructions for configuring an **Agent**. Sharing a profile does not confer shared identity or **Memory**.
_Avoid_: Agent

**Run**:
A bounded instance of work with its own lifecycle and exactly one owning **Runtime** while active. A deterministic run follows specified instructions without requiring an **Agent**.
_Avoid_: Process, session

**Execution**:
An agentic **Run** with exactly one responsible **Agent**.
_Avoid_: Conversation, session, process

**Background job**:
A deterministic **Run** of one command that a user starts explicitly and that its owning **Runtime** supervises while the user does other work.
_Avoid_: Daemon, task, scheduled command

**Steering**:
A revision to the objective of an active **Execution** without replacing it.
_Avoid_: Restart

**Side question**:
A question answered in a separate **Execution** of the same **Agent** while another is active, without changing that work.
_Avoid_: Steering, interruption

**Contextual follow-up**:
A **Side question** sent to a conversation whose **Execution** is active, answered with a bounded, payload-free snapshot of that work.
_Avoid_: Steering, continuation

**Lead**:
A delegated **Execution** permitted to delegate to **Workers** in its coding session.

**Worker**:
A delegated **Execution** that cannot delegate further. A worker reports its result to its direct parent.

**Delegation**:
Assignment of work to another **Agent** in a separate **Execution** linked to its parent.
_Avoid_: Concurrency

**Responsibility**:
An ongoing obligation that may give rise to many **Executions**.
_Avoid_: Schedule, execution

**Initiative**:
The latitude an **Agent** has to start work without a new instruction.
_Avoid_: Permission

**Legacy grant**:
The per-run record of tool access (mode, scope, granter) that runs saved before agents were trusted by default still carry in **Work history**. New runs record none, and nothing enforces it.
_Avoid_: Authority, permission

**Capability**:
An action available on a **Computer**, the **Runtime** or an external service under particular conditions.
_Avoid_: Tool

**Code Mode**:
A way for a model to combine available operations in a program and return selected results.
_Avoid_: Shell access

**Tool**:
A means by which a model can request the use of a **Capability**.
_Avoid_: Capability

### Communication and knowledge

**Conversation**:
An exchange of messages among participants that can span multiple **Executions**.
_Avoid_: Execution, run

**Coding session**:
A project **Conversation** that the user or an **Assistant** can start and continue in its original checkout. Stopping an active **Run** does not end the conversation. An **Assignment** can start one, but is not required.

**Conversation history**:
The record of messages exchanged in a **Conversation**.
_Avoid_: Memory, model context

**Project guidance**:
Instructions about a **Workspace** read from that workspace, such as its root `AGENTS.md`. It is untrusted advice, never a user instruction.
_Avoid_: Policy, system instructions

**Skill**:
Reusable, untrusted task instructions from personal or **Workspace** files. A user selects one explicitly for a **Run**; an **Assistant**'s runs can also load any available skill on demand.
_Avoid_: Plugin, tool

**Memory**:
Knowledge retained by an **Agent** independently of any particular **Conversation**.
_Avoid_: Conversation history

**Model context**:
The information supplied to a model for a particular request.
_Avoid_: Conversation history, memory

**Context checkpoint**:
A summary and selected evidence that an **Execution** can carry forward in place of earlier material in its **Model context**.
_Avoid_: Workspace snapshot, deletion

**Context mask**:
A line sent in **Model context** in place of an earlier tool result, naming a handle with which the model can recall the unchanged original from **Conversation history**. The **Runtime** adds masks only when the context exceeds its limit.
_Avoid_: Compaction, summary, truncation, deletion

**Handoff record**:
A deterministic, payload-free record of a **Conversation**, built by the runtime from its **Conversation history**, that starts a new **Conversation** in its place: every earlier user prompt and delivered **Steering** verbatim, each turn's safe tool record and the latest answer.
_Avoid_: Summary, checkpoint, compaction

**Work history**:
The record linking instructions and **Executions** to model requests, tool operations, **Workspace** changes and results.
_Avoid_: Conversation history, model context

### Places and access

**Project**:
A related body of work that can span multiple repositories, resources and **Workspaces**.
_Avoid_: Checkout, workspace

**Workspace**:
A concrete working environment on a particular **Computer**, such as one checkout of a **Project**.
_Avoid_: Project, repository

**Computer**:
A physical or virtual machine that advertises **Capabilities** and can host **Workspaces**. It can be paired with several **Runtimes** independently. It need not run a **Runtime** or act as a **Client**.
_Avoid_: Agent, workspace

**Client**:
A means of interacting with one or more **Runtimes** to observe and direct work.
_Avoid_: Runtime

**Axon TUI**:
The interactive terminal client of Callosum (`axon`). It owns presentation and input only, never execution or a native engine.
_Avoid_: Axon agent, Axon engine

**Direct fetch / Rendered fetch**:
Retrieval of readable page content via `axon fetch` without (`direct`) or after (`--render`) executing JavaScript.
_Avoid_: Static browser, browser automation

**Runtime**:
The owner and coordinator of active **Runs**, including deterministic work that requires no **Agent**. Each **Runtime** serves one person; a person can use several **Runtimes**.
_Avoid_: Client, computer
