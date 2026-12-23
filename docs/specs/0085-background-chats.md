# Runtime-owned chats (#19)

Accepted direction: a chat is never a foreground process owned by its window. Use the existing running host. No startup wizard, fallback to in-process inference after an error, new daemon or service installation. Extend [hosted connectivity](0016-hosted-connectivity.md) and [coding sessions](0083-coding-sessions.md) in line with [one owner](../adr/0003-execution-ownership.md).

A client can stop listening without cancelling work. Explicit Stop still targets one active run. Reopen or attach from a fresh client to see progress and the saved outcome. Starting in a new worktree must preserve settings and report the resulting checkout. A disconnected request never silently starts again. Keep paired clients' authority unchanged.
