# 0066 — Invoke a skill in desktop chat

**Status:** Accepted for implementation by the desktop skill invocation request. Extends [0028](0028-skills.md) and [0059](0059-assistants-across-projects.md#skills); related to [#19](https://github.com/cheetahbyte/project-callosum/issues/19). Evidence: those contracts and `MessageField` at `3ea3f32` (Return sends, Shift-Return edits).

Type `/skill` at the start of the existing composer to browse names, sources, and descriptions. Filter after `/skill `; choose with the keyboard or pointer. Choosing only completes the command in the draft. Add a message and explicitly send `/skill NAME MESSAGE`; only `MESSAGE` is in the transcript. Escape dismisses the picker without editing the draft. Incomplete commands never send. Ordinary prompts do not change.

Main assistant chats see user skills only. Project assistant chats use their own checkout; coding chats use their conversation checkout. User skills win collisions. List usable, unshadowed skills only; each send resolves the named skill afresh at the runtime. Missing or invalid selections refuse the entire send and leave the draft available. Existing automatic assistant discovery and profile pins still apply. The selected body is labeled system context for one send, not a hint, profile change, tool grant, or instruction replay. Text-only steering cannot invoke skills.

Non-goals: changing the layout, invocation from other clients, skill installation/distribution, or multiple picks per desktop send.

## Proof

- Temporary user and project skills and a scripted provider verified labeled system context, refusal before dispatch, and no replay in [runtime fixtures](../../internal/runtime/desktop_skills_test.go) and [hosted bridge fixtures](../../cmd/callosum/bridge_test.go). The project chat also works while a separate assignment holds the checkout writer, without supplying tools to that turn.
- [Desktop fixtures](../../apps/desktop-old/Tests/CallosumDesktopUITests/SkillInvocationTests.swift) verified completion without sending, ordinary prompts, exact draft retention on refusal, and typed transport. The combined Go build, tests, race tests, vet and lint and the full Swift suite passed on `main` with [0067](0067-desktop-subagents.md). No live inference was used. Native keyboard, pointer, and VoiceOver behavior were not manually verified.
