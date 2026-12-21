# Assistant profiles implementation plan

**Source:** [Spec 0057](../specs/0057-assistant-profiles.md), approved Crumble phase 2 #4, #18, #19. This plan records the worktree changes on `callosum/assistant-profiles` over `716dfab`; the checks below are handoff steps, not results from this docs pass.

## Slices

Save/read first; desktop editing and chat activation both consume that contract and can be verified independently afterward.

1. **Save and read offline.** Migration `0025_assistant_profiles.sql` and `internal/history/assistant_profile.go` store instructions plus ordered skill names by stable ID; check active identity and replace in one write transaction. `internal/runtime/assistant_profile.go` owns `AssistantProfile(ctx, id)` and `SetAssistantProfile(ctx, id, p)`: validate UTF-8 instructions without NUL and validate names and usability with user-only `skills.ActivateUser`. `cmd/callosum/assistant_profile.go` exposes `assistant profile ID [--set]` and the spec's JSON contract, filtering the catalog to usable user skills. Verify the migration preserves existing identities, read/write/clear survive reopening, invalid writes preserve both fields, and archived IDs are rejected (`assistant_profile_test.go` in history, runtime, and CLI).
2. **Apply the profile to interactive chat.** `internal/runtime/project_chat.go` sets the private `Request.assistantProfileID` from the admitted route, not from client input. Durable preparation resolves it to `inference.Durable.Assistant` (`AssistantContext{Instructions, Skills}`); `Durable.CheckContext` and `RunDurable` use the same system prompt, and the text-only request carries it too. Preserve existing workspace guidance and tool policy. `project_chat_profile_test.go` checks reload/clear, user-only resolution, refusal and retry, context limits, and unchanged transcript/tools; `project_chat_concurrency_test.go` checks writer-busy chat.
3. **Edit in desktop Settings.** `CallosumKit/AssistantProfile.swift` wraps the CLI with `assistantProfile(id:)` and `setAssistantProfile(id:instructions:skills:)`. `AssistantsModel` and `AssistantsPanel` give `AssistantProfileEditor` and `AssistantProfileSection` a fixed ID/executable/checkout target so a selection change cannot retarget a save. Keep save/revert local to the draft; show stale skills and errors without starting work. Verify stdin/response handling and draft/save behavior with `AssistantProfileTests` and `AssistantProfileEditorTests`.

## Offline integration checks

From the repository root, expect these to pass before integration:

```sh
go test ./internal/history ./internal/runtime ./internal/inference ./internal/skills ./cmd/callosum
go test -race ./internal/runtime -run 'TestAssistantProfile|TestProjectAgentChat|TestProjectChatConverges'
swift test --package-path apps/desktop --filter 'AssistantProfile|AssistantsModel'
```

Manual: in a disposable data directory, open an assistant's Profile, save, reopen, edit and revert. Remove a selected user skill and confirm it is marked unavailable when reopened. No live model is needed. Review against spec 0057 before the [combined integration checks](../engineering.md).
