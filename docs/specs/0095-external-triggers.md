# 0095 — Event-triggered responsibilities

**Status:** Accepted · M7 follow-up · [#29](https://github.com/cheetahbyte/project-callosum/issues/29)

A [recurring check](0038-recurring-responsibilities.md) cannot react to a build failure when it happens. Let a user route events from different sources to an existing [responsibility](../../GLOSSARY.md) through one provider-independent rule. The assigned assistant investigates each distinct event without another user message, and the result survives reload. Per [deterministic automation](../adr/0004-deterministic-automation.md), matching and dispatch use no model; only the investigation does.

Evidence at `bd8a336`: `Runtime.Trigger` (`internal/runtime/assistants.go`) is the one entry point of assistant work. It checks workspace and ended state, records the trigger, starts an ordinary run in a new conversation and refuses a repeated trigger ID whose run was accepted. [Host-owned jobs](0047-host-owned-jobs.md) record their actual ending on the host.

## Contract

- **Event.** Every source produces the same normalized record: source name, kind (`build.failed` in this slice), subject (for example a branch or job name), a dedupe key unique within the source, an optional link and a bounded summary. Rules see only this record, never provider fields.
- **Rule.** `assistant on-event --source ci --source job --kind build.failed [--subject TEXT] RESPONSIBILITY_ID` saves one rule for either registered source in that checkout. Repeat `--source` to select sources. A new source translates its own events into the same record; matching and dispatch do not change. A rule targets one existing, active responsibility of this workspace. It cannot create or reassign responsibilities, start other work or name another checkout. Removing a rule or ending the responsibility stops future admission, not accepted work. List and remove rules from any client.
- **Sources in this slice.**
  1. A generic **webhook**: an opt-in runtime HTTP listener on an explicit address, off by default. Each registered source has its own secret held by the runtime, not in rules or history. A request must carry an HMAC-SHA256 signature over a timestamp and the raw body, within a five-minute window. Reject unsigned, stale, oversized or malformed requests before recording anything. The verified registration determines source and workspace, not the JSON body. Reject conflicting identities.
  2. A **host-owned job** explicitly registered as a build that ends with a nonzero exit code produces `build.failed` from source `job`, subject the job's request ID, dedupe key the job ID. No network.
- **Dispatch.** The runtime records each accepted event with its disposition: unmatched, matched, duplicate, refused or started run. A match calls the existing trigger path with a trigger ID derived from rule, source and dedupe key. The runtime supplies the event to the prompt as untrusted data, never as instructions. Each matching rule attempts admission independently under the existing workspace writer limit.
- **Deduplication.** After admission, redelivery of the same workspace, source and key for that rule starts nothing and records `duplicate` with the existing run. A changed payload under the same key is refused. Different keys with identical content are distinct events.
- **Busy or failing.** Trigger semantics apply: a busy workspace or refusal leaves the event recorded without a run, and a later redelivery of the same key may start it. No automatic retry, backlog replay or catch-up after the listener was down.
- **Visible result.** The run is ordinary assistant work with attribution, scoped memory, limits and cancellation. `assistant events` lists recent events with source, kind, subject, disposition and run link. The [inbox](0039-ade-inbox.md) retains the latest trigger per responsibility. [Today](0092-today.md) shows one outcome per run. After reload, a client shows the event and the assistant's saved answer in the linked conversation. Do not copy prompts, memory or tool content into the event list.

## Failure and cancellation

Canceling the run ends that investigation only; the event stays recorded as started. Stopping the listener refuses new deliveries. A crash after recording an event but before acceptance leaves it without a run; a redelivery may start it. A webhook response reports only the disposition, not run content.

## Non-goals

Provider-specific adapters (GitHub, GitLab, Buildkite), polling, event kinds other than `build.failed`, filters beyond source, kind and exact subject, public exposure or TLS termination, automatic retry, assistant-created rules, proactive replies in the main conversation ([0054](0054-proactive-session-replies.md)) and external messages.

## Acceptance

Direct runtime tests with disposable workspaces, controlled time and counted scripted inference, plus one built runtime with real Go clients and a loopback provider:

1. One rule receives a signed webhook `build.failed` event and, after that investigation completes, a failing registered build job. Each starts one investigation without another user message, attributed to the responsibility's assistant.
2. Redelivering either event, including concurrently, records `duplicate` and starts no inference.
3. An unsigned, stale or badly signed webhook, an unmatched event and an event for an ended responsibility start no inference.
4. A busy workspace records the event without a run; redelivery after the workspace frees starts it once.
5. After restarting the runtime and reopening a client, `assistant events` and the conversation show each event, its disposition and the saved answer.
6. The prompt quotes the event as data, and an event summary containing instructions does not change the rule or target.

## Decision

Start with signed webhooks and failing host-owned build jobs. The latter exercise the same rule locally without relying on any provider.
