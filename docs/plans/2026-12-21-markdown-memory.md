# Markdown memory (#18)

Spec 0042 on d02335f. Go stdlib, store integration and migration in one branch. No hidden daemon or vault edits.

1. Storage owner: internal/history and any new internal package for note files. Implement all history read paths and mutation/migration. Contract: (*Store).MigrateMemory(ctx context.Context) (int,error) returns newly migrated count, (*Store).MemoryPath(ctx context.Context,id string) (string,error) returns absolute path of active file. Own migration 0015 if needed. Implement root selection through history.OpenWithMemory(ctx context.Context,dir,memoryDir string)(*Store,error), Open delegates with empty default. Direct TDD, SQLC, recovery and scope tests.
2. Runtime owner: internal/runtime only, including OpenWithMemory use, options and environment, Runtime.MigrateMemory and Runtime.MemoryPath matching store methods, exercise real Trigger, named follow-up and project behavior. Tests can be red pending storage; integration will combine. No CLI logic.
3. Proof owner: scripts/memory-smoke.py only. Isolated real CLI and scripted loopback proof of external edits, privacy and forgetting using existing daily-smoke fixture. Run red on base. Integration owns green.
4. Integration owns cmd/callosum CLI, help, docs, combined verification (Go, race, lint, vet, SQLC, Swift and smoke). No write to real data, real Obsidian vault or GitHub.
