# Parallel assistant work (#4, #7, #18, #19)

Base: 716dfab. Keep delivery independent of live credentials or existing Crumble data.

- 0056: integrations team on main owns MCP registry, assignment, discovery and project chat routing.
- 0057: profile team in assistant-profiles owns persistent instructions and explicit skills per stable assistant ID, activation for project chat, CLI and settings. Verify scope, removal, context limits, reload and failures.
- 0058: standalone-chats team owns the non-project conversation path and UI. Use durable assistant identity and a dedicated private working directory. Verify first send, resume, cancellation, failure, isolation and restart.

Each team owns its spec and focused tests, including direct runtime tests. Shared edges: assistant settings and turn construction. Integrate in order 0056, 0057, 0058; ensure standalone chats use the same assistant capabilities. Review combined diff, test with local fixtures, Swift tests, Go build, full tests and race, vet, lint before pushing main.
