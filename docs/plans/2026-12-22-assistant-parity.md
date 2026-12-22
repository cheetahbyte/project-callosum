# Personal assistant parity (#13, #19)

**Goal:** manage a paired assistant from the Mac exactly where local assistants are managed. Follow [0074](../specs/0074-multi-runtime-desktop.md), [0057](../specs/0057-assistant-profiles.md), [0001](../adr/0001-deployment-parity.md) and [0015](../adr/0015-unified-client.md). User approved the parity audit follow-up on 59731d0. Use the existing authenticated service and existing runtime operations. No generic command executor, local fallback, inferred path mapping, runtime switching or new account policy. Never transmit credentials via arguments. Old hosts must fail visibly. Opening settings must start no work.

## Interfaces

Use `callosum host assistant --credential-file - manage` with a single bounded JSON object on stdin: `{"credential": <existing raw enrollment JSON object>, "request": {"action":"...", ...}}`. Credential only goes to the local CLI. Return existing local view JSON directly, no wrapper. Fields as follows, all IDs stable strings:

- `detail` + `id` → `read assistant` JSON. `create` + `name`, `remove` + `id`, `remember` + `id,text`, `avatar` + `id,avatar` (local avatar object) → success, response may be ignored.
- `profile` + `id`, `set-profile` + `id,instructions,skills,revision` → existing profile JSON (skills array). `projects` → `read projects`. `add-project`, `remove-project` + `id,project_id` → success.
- `integrations` → integration list JSON. `assign-integration` / `unassign-integration` + `id,server` → same JSON. `test-integration` / `remove-integration` + `server`, `add-integration` + `definition` (inline JSON object, not client path) → same JSON. Only explicit user action can test or add a server. Never return definitions/secrets.
- `assign` + `id,objective`, `end` + `id,responsibility_id` → success, always on owning runtime and only within its actual workspace rules. No Mac checkout sent.
- Chat uses existing flags plus `--skill NAME`; `skills` returns same JSON as local skill discovery. `project-turns ASSISTANT_ID RUN_ID` returns the owning assistant's saved work transcript as local conversation JSON, not an arbitrary workspace path. Failure leaves navigation on the host.

## Tasks and acceptance

1–4 independent against these contracts. Coordinator owns docs, integration, menu bar and final verification. No commits. Use `implement` and TDD; run only focused tests per worker, no live inference. Ask parent for any contract conflict.

1. Go management: new management files and tests in internal/hosted, its client and wire, cmd/callosum. Route via internal/hosted/assistants.go and cmd/callosum/hosted_assistant.go immediately after `sub := flags.Arg(0)` only; other hunks owned by 3. May add focused runtime helpers. Test directly through authenticated host for offline CRUD, stale edits, scoped assignments, revocation. Test stdin as deployed. Run focused `go test -race ./internal/hosted ./cmd/callosum -run Manage`.
2. Mac Settings: apps/desktop assistant settings views and models, PersonalHosts.swift, new Kit management files and tests. Preserve local settings. Integrate creation target, selection, editing and assignments, refresh, guard same IDs, stale Mac drafts and disconnect. Only assistant Settings portions of SettingsView.swift and AppModel.swift (menu bar owned by coordinator). Run `swift test --package-path apps/desktop --filter Assistant`. Do not edit PersonalHost.swift or standalone chat files.
3. Go chat: existing hosted chat files, CLI chat and tests. Own hosted_assistant.go except task 1 dispatch. Add explicit skill activation, discovery and scoped project work navigation. Test host-run skill and project reads with direct and CLI tests, `go test -race ./internal/hosted ./cmd/callosum -run 'Skill|ProjectTurns'`. Keep typed management separate.
4. Mac chat: PersonalHost.swift, StandaloneAssistantChat.swift, StandaloneAssistantChatView.swift, related avatar chat views, new files, tests. Use host models, skill commands, project result navigation, avatar application. Test no fallback, correct command payloads, active owner and retry. Run `swift test --package-path apps/desktop --filter PersonalHost`. Task 2 provides `PersonalHostCommand.setAvatar(_ avatar: AssistantAvatar, for assistantID: String) async throws` in an extension. No edits to AppModel or SettingsView.
5. Coordinator: persist runtime-qualified menu choice and open matching chat. Test collisions and unavailable host. Verify new operations across two paired processes and local state, run full Go checks per AGENTS and desktop tests. Manual: confirm visible Settings edits and navigation from the user's Mac to their Linux instance. No deployment, changes to real accounts, commits or pushes.

## Deviations

- Hosted responsibilities can be assigned and ended. Triggering a check or continuing a responsibility conversation still requires a local checkout. Project results linked by a hosted main chat open as a read-only transcript.
- Hosted model defaults remain per runtime; users can override them for a message. The menu bar persists the runtime address with the selected assistant ID.
- The two-host integration test exercises the real Mac command boundary over stdin against two loopback hosts. Swift tests use scripted commands. Confirm the full pairing and editing flow on a real Mac and Linux host separately.
