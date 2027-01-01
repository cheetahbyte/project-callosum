# Terminal parity for the Go client

Contract: [Terminal parity](../specs/0007-hosting-and-connectivity.md#terminal-parity).

| Slice | State |
| --- | --- |
| Saved turns, operation results, live detail | Implemented |
| Read-only turns | Implemented |
| Queue with per-message settings | Implemented |
| Subagent list and stop | Implemented |
| Context, handoff record, model window and image input | Implemented |
| Registered MCP servers, job listing detail | Implemented |
| Model-started background commands with end notification | Implemented |
| Login shell environment for agent commands | Implemented |
| Web search and fetch | Left to MCP servers |
| Side questions without an active run | Open |
| Compaction in place | Open: a handoff starts a linked conversation instead |
| Axon adapter on these calls, then the move to `apps/axon` | Next |
