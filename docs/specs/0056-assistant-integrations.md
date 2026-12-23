# 0056 — Assistant MCP integrations (#7, #19)

Proposed → Accepted by the requested milestone. At 716dfab [0030](0030-mcp-stdio-server.md) attaches one definition per invocation; [0050](0050-project-agent-chat.md) gives chat a durable assistant identity. Apply [trusted agents](../adr/0011-trusted-agents.md) without extending automatic work.

From Settings → Integrations register several existing trusted local JSON definitions by absolute path. Pin content, not a mutable pointer. List names and assignments without launching. Explicit Test discovers tool names with bounded waits and safe errors. Assign independently per assistant; removing drops assignments. On every user-started tool-capable dedicated project chat turn resolve that assistant's current set, launch only on demand, route by name and close on cancellation or completion. Reject changed or unsafe definitions before execution. Preserve server authority. No HTTP, composer, automatic replies, delegation or secret management.

Acceptance: register two fake servers, reload, test, assign, discover and call in chat including a later turn, then detach/remove and confirm unavailable. Check another assistant, changed files, failure and cancellation without a paid model.

Implemented on main. Migration 0024 stores references and assignments in the assistant database. [Plan and CLI contract](../plans/2026-12-21-integrations.md). Direct proof: `go test ./internal/runtime ./cmd/callosum -run 'Integration|MCP'` exercises fake stdio servers and scripted inference, including reload and cancellation. From apps/desktop-old, `swift test --filter IntegrationsSettingsTests` exercises settings against a CLI fixture, not a native picker or live server.
