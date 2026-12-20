# First continuation · M2

**Goal:** Close the CLI, inspect a saved conversation offline and continue with one new prompt. Preserve M1 ephemeral behavior. See [storage](../specs/0006-storage.md), [messages](../specs/0007-conversations.md), [context](../specs/0009-context-resume.md).

## Decisions and constraints

Use modernc v1.64.0 and SQLite locally. Messages persist until explicit deletion. Keep transcript separate from operational metadata. Relevant original tool results belong in separately controlled context storage later, not diagnostics. Bind the initial directory and provider endpoint/upstream/model; don't infer reassignment or grant tools. Use OS locks, not PID timeouts. No durable tool runs, replay, model switching, deletion UI, automatic compaction or import yet.

## Tasks

1. Opus: internal/history, root go.mod/go.sum and sqlc config. Independent. Implement a private SQLite store with migrations, advisory lock across a turn, acceptance before dispatch and atomic terminal record. Use real temporary DB tests. Public Go contract in package history:

```go
Open(ctx context.Context, dir string) (*Store,error)
(*Store).Close() error
(*Store).List(ctx context.Context, workspace string) ([]Summary,error)
(*Store).Show(ctx context.Context, workspace,id string) ([]Turn,error)
(*Store).Begin(ctx context.Context, b Binding, id, prompt string) (*Pending,error) // blank id creates
(*Pending).Finish(ctx context.Context, answer, outcome string) error
(*Pending).Close() error // releases lock even on failure
// Binding{Workspace, Endpoint, Upstream, Model string}; Summary{ID, State string; Updated time.Time}; Turn{Prompt, Answer, Outcome string}; Pending{ID,RunID string; Prior []Turn}. ID means conversation ID. Sanitized errors only.
```

2. Opus: internal/inference only. Independent. Add `type Turn struct{Prompt, Answer, Outcome string}` and `RunConversation(ctx context.Context,cfg Config,runID string,prior []Turn,prompt string,obs Observer)(Result,error)` using supplied run ID, only confirmed completed pairs plus new prompt, fail visibly on excess context. Expose `Validate(ctx context.Context,cfg Config,prompt string) error` reusable before admission. Scripted provider tests. No storage dependency.
3. Coordinator: cmd/callosum CLI + tests, consumes 1 and 2. `CALLOSUM_HOME` or ~/.callosum. Prove persistence over processes, inspection without credentials, new request ordering, error handling and no storage for ephemeral. Run build, tests, race, vet.
4. Sol: README getting started only. Describe commands, privacy and limitations; no blockers.

## Deviations

None at draft time.
