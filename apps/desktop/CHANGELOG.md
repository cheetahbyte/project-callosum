# Changelog

These notes ship with the update, readable by anyone with its address: they show in the update window and on the release page.

## 0.2.6

- Assistants and MCP servers have simpler settings pages, with everything on this Mac and your paired hosts in one list.
- Add an MCP server by typing a command or a URL. You no longer need a definition file. Commands can be a program name, a full path or a path starting with `~/`. URL servers can use a token in a header; signing in through a browser is not supported yet.
- Every assistant can now use all available skills when it needs them. The skill selection from 0.2.5 is gone, and earlier selections are ignored.
- Choose an assistant’s MCP servers under Projects & tools, which replaces the Integrations tab.
- Fixes scrolling in long lists.

Update paired hosts too: older ones refuse URLs, program names and `~/` paths. Before returning to 0.2.5, remove the servers that use them.

## 0.2.5

- Create and configure assistants on this Mac or a paired host. Edit instructions, skills, memory, avatars and project assignments in Settings.
- Choose a model and reasoning level for an assistant’s main chat. Changes apply to the next message.
- Register and test MCP servers under Settings → MCP servers. Choose which servers each assistant can use in its Integrations tab.
- Archive an assistant without losing its history or notes. Archiving is permanent and keeps the name reserved.

## 0.2.4

- Choose separately whether to receive notifications for finished coding chats and new assistant messages. Click a notification to open its chat.
- See an assistant’s linked coding chat while work is still running. The assistant can follow up on blockers and request verification without waiting for another message.
- Collapse Recents, find chats by their original title, and see shorter titles for new chats. Automatic titles use one extra DeepSeek V4.1 Flash request through Soma when available. This sends up to 1,000 characters of your first message, even if your chat uses another provider.
- Local runtimes now pick up future updates when idle. Check pending updates and paired host versions in Connections.

Before upgrading, let active work finish and back up your Callosum data. Restart older runtimes once. Returning to 0.2.3 requires restoring the backup.

## 0.2.3

- See what a coding chat is doing and when it last made progress. If it stops, Callosum keeps the failure reason.
- If a coding chat disconnects, Callosum follows the existing run when it reconnects instead of sending your request again.
- A chat pinned to a paired Computer can copy files you attached in that conversation into the selected workspace.

For remote chats and files, update the runtime, Computer hub and connector too. Let active work finish before restarting them.

## 0.2.2

- Ask an agent to attach a screenshot, PDF or other file to its reply. The chat keeps a copy even if the original moves or the Computer disconnects.
- Click an image to enlarge it, preview a document with Quick Look, or use Copy and Save As.
- Chats pinned to a paired Computer can now use its desktop controls when available.

For remote files, update the runtime, Computer hub and connector too. Let active work finish before restarting them.

## 0.2.1

- Choose where a new chat lives and where its tools run. For example, keep your chat on this Mac and run commands in a paired Mac mini’s workspace. Files aren’t copied between computers.
- Set a default destination in Settings → New chats, override it for a project, or choose a different destination for just one chat. Existing chats keep their original destination.
- If a selected Computer is unavailable, the message stays in the composer instead of running locally.
- Updated icons throughout the Mac app.

To choose a Computer on a paired runtime, update that runtime too. Let active work finish before restarting runtimes.

## 0.2.0

- Open Today to answer questions, check running tasks and revisit recent results across projects.
- While a project chat is working, press ⌥Return to queue the next task or type `/side` to ask a question in a separate tab. If work stops or fails, queued messages wait for your approval.
- Open a terminal or review file changes alongside your chat. Drag files or paste screenshots into the composer.
- Select a project to browse its sessions and workspaces. Optional cleanup archives idle, merged workspaces for recovery. It’s off by default.
- Open Feedback to see roadblocks agents reported and jump to the original conversation.
- Use Automations to have an assistant investigate failed builds. Webhooks and local build watchers require separate setup.

Restart running Callosum runtimes after their work finishes to use the new features.

## 0.1.2

- Drag the effort slider in the composer to adjust reasoning, or use the arrow keys to step between supported levels.
- Reopen the model picker without waiting for Soma. Use the reload arrow to fetch the latest models.
- The Mac app now uses SF Symbols and shows the Callosum logo in new chats.

## 0.1.1

- Assistants on this Mac can be used from the new iPhone app, which is in testing. It also shows project chats and lets you answer questions.

## 0.1.0

First release of the new Mac app.

- Chat with your assistants from the menu bar.
- Assistants on this Mac and on paired hosts side by side.
- Project chats with Code Review.
- Callosum now updates itself.
