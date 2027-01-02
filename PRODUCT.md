# Callosum product decisions

## Long-running agents

Never terminate an agent run solely because of elapsed time or inactivity. Autonomous work can take hours, and silence alone does not establish failure. Surface suspected stalls so the user can decide whether to intervene.

## Runtime updates

Local runtimes should pick up replacements automatically when idle. A finished assistant reply can still own delegated work, so the host must check its actual work before restarting. Show a pending update while it waits. Paired hosts report their version and remain under their own operator's control.

## Uncertain remote operations

An unknown remote tool outcome alone must not end the agent run. Tell the agent the operation may have taken effect. Never retry it automatically: verify the remote state before repeating an action to avoid duplicate side effects. If verification is impossible, continue independent work and report what remains uncertain.

## Work during a live reply

Steer the current run with Enter, queue a new turn with Option+Enter, or open a separate contextual chat with `/side`. Side chats stay tool-free so they cannot interfere with the working checkout. Only a successful turn advances the queue automatically: later instructions may depend on work that did not finish. A failure, stop or interruption holds the queue for the user.

## Agents sharing a folder

Several agents and background jobs may work in the same folder at once. A chat can hold its folder for hours while delegated work runs elsewhere, and refusing other work until then costs more than an occasional conflict. File edits are refused when the file changed since the agent read it. The accepted cost is that shell and Git commands can still interfere; worktrees are offered for separation, never required. Only cleanup and incoming transfers need a folder alone, so a checkout is not removed or replaced under a working agent.

## Background commands

An agent may start a command in the background and keep editing while it runs, including across turns. Development servers and long checks are useless if the agent must wait for them. The accepted cost is that the command can see or change files mid-edit. When such a command ends by itself, the agent is told and continues without a user message. After a failed or stopped turn it is not, and a command stopped on purpose stays silent.

## Assistant follow-through

The assistant owns the requested outcome. A coding session can finish successfully while reporting an unresolved blocker. The assistant should continue authorized work, verify the result and keep the user informed without waiting for a reminder. A worker's report cannot expand the user's authorization. Stop at an explicit cancellation, a real decision or a lack of progress. Preserve pending follow-ups across host restarts without repeating accepted work.

## Proactive assistant collaboration

A user's assistants may contact each other on their own initiative, without a new user request or approval per message. Users should not have to relay findings between colleagues. Communication does not grant authority to act on the user's behalf.

## Assistant skills

Every assistant can use every skill available where it runs and loads one when the task needs it. Users should not have to maintain a selection per assistant, and a stale selection must not block a message. Selections saved by earlier releases are ignored.
