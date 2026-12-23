# A chat client observes work owned by the runtime

Use the existing host for saved chat turns. Starting a turn submits a request once. The host owns the deadline, workspace, credentials and execution; the sender follows the stream like any other observer. Closing the window or losing the connection ends observation. An explicit interrupt targets the accepted run ID. Stopping the runtime still ends its active work.

This applies [execution ownership](0003-execution-ownership.md) to ordinary prompts, resumes and local assistant and project chats. A host-provisioned checkout belongs to the originating host even after reopening the chat. The checkout and the host's address need not coincide. Local-only options and diagnostics do not expand paired clients' access.

Do not start a second runtime, silently fall back to in-process inference, or retry an uncertain submission. Reuse the running runtime. Read-only inspection does not start inference. One-shot ephemeral commands are not saved chats.
