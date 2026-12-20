# Project Callosum

Callosum supports both temporary assistance and ongoing work across computers.

## Language

### Actors and work

**Agent**:
A distinct actor that pursues objectives by choosing and taking actions. It may be unnamed, idle or engaged in several concurrent **Executions**.
_Avoid_: Bot, session

**Profile**:
Reusable preferences and instructions for configuring an **Agent**. Sharing a profile does not confer shared identity, **Memory** or **Authority**.
_Avoid_: Agent

**Run**:
A bounded instance of work with its own lifecycle and exactly one owning **Runtime** while active. A deterministic run follows specified instructions without requiring an **Agent**.
_Avoid_: Process, session

**Execution**:
An agentic **Run** with exactly one responsible **Agent**.
_Avoid_: Conversation, session, process

**Steering**:
A revision to the objective of an active **Execution** without replacing it.
_Avoid_: Restart

**Side question**:
A question answered in a separate **Execution** of the same **Agent** while another is active, without changing that work.
_Avoid_: Steering, interruption

**Contextual follow-up**:
A **Side question** sent to a conversation whose **Execution** is active, answered with a bounded, payload-free snapshot of that work.
_Avoid_: Steering, continuation

**Delegation**:
Assignment of work to another **Agent** in a separate **Execution** linked to its parent.
_Avoid_: Concurrency

**Responsibility**:
An ongoing obligation that may give rise to many **Executions**.
_Avoid_: Schedule, execution

**Initiative**:
The latitude an **Agent** has to start work without a new instruction.
_Avoid_: Authority

**Authority**:
The actions an **Agent** is permitted to take and the resources it may access.
_Avoid_: Initiative

**Approval**:
A decision authorizing a specified action on particular resources within a defined scope and duration.
_Avoid_: Blanket permission

**Capability**:
An action available under particular conditions and permissions.
_Avoid_: Tool

**Code Mode**:
A way for a model to combine permitted operations in a program and return selected results.
_Avoid_: Shell access

**Tool**:
A means by which a model can request the use of a **Capability**.
_Avoid_: Capability

### Communication and knowledge

**Conversation**:
An exchange of messages among participants that can span multiple **Executions**.
_Avoid_: Execution, session

**Conversation history**:
The record of messages exchanged in a **Conversation**.
_Avoid_: Memory, model context

**Project guidance**:
Instructions about a **Workspace** read from that workspace, such as its root `AGENTS.md`. It is untrusted advice and never confers **Authority**.
_Avoid_: Policy, system instructions

**Memory**:
Knowledge retained by an **Agent** independently of any particular **Conversation**.
_Avoid_: Conversation history

**Model context**:
The information supplied to a model for a particular request.
_Avoid_: Conversation history, memory

**Context checkpoint**:
A summary and selected evidence that an **Execution** can carry forward in place of earlier material in its **Model context**.
_Avoid_: Workspace snapshot, deletion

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
A physical or virtual machine on which actions can be performed. It may be shared or dedicated.
_Avoid_: Agent, workspace

**Client**:
A means of interacting with one or more **Runtimes** to observe and direct work.
_Avoid_: Runtime

**Runtime**:
The owner and coordinator of active **Runs**, including deterministic work that requires no **Agent**.
_Avoid_: Client, computer
