# Assistant integrations — 0056

Goal: persistent assistant MCP from Settings. Reuse 0030 rather than copying secrets into SQLite or maintaining Swift defaults that headless chat cannot see.

## Interfaces
A: runtime (*Runtime).Integrations(ctx context.Context, action, value, assistantID string) (IntegrationsView,error). action list/add/test/remove/assign/unassign; value empty for list, absolute file for add, server name otherwise. assistantID only for assign/unassign. JSON B: {"version":1,"servers":[{"name":"demo","assistant_ids":[]}],"tools":[]} (tools strings for test). CLI `integration ACTION [VALUE [ASSISTANT_ID]]` emits B. C: runtime (*Runtime).assignedMCP(ctx context.Context, assistantID string) ([]mcp.Definition,error).

## Tasks
Parallel against interfaces; final verification 1 → 2,3 → 4. Each owner write failing behavioral tests then implement and rerun focused checks.
1. Registry Sol owns new runtime/integrations*.go, internal/history if needed, produces A,C. Test persistence, trust, discovery with `go test ./internal/runtime -run Integration`.
2. Chat Sol owns other runtime, inference and mcp files; consumes C. Test actual multi-server routing and reload with `go test ./internal/runtime -run MCP`.
3. CLI Sol owns cmd, consumes A produces B. Exercise roundtrip `go test ./cmd/callosum -run Integration`.
4. Desktop Sol owns apps/desktop consumes B. Test settings and assistant selection with focused Swift tests.

## Deviations

Task 1 uses migration 0024 to keep assignments transactional with assistant identity. Task 4 verified against a fixture; native picker smoke test remains manual.
