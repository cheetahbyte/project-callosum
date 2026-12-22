# Desktop subagents — ownership and checks

Source: [0067](../specs/0067-desktop-subagents.md). Shared dirty `main`; no
commits, issue writes, live inference, or unrelated edits. Only Sol Medium workers.

- **Go worker:** runtime/history only, prefer new delegation read files and tests;
  minimal additive connection in `internal/runtime/clientread.go`. Use the
  existing `read conversation` version envelope: optional top-level `subagents`
  array, empty on supported empty conversations, with `run_id`, `parent_run_id`,
  `brief`, `depth`, and `status` (`running`, `completed`, `failed`, `cancelled`,
  `interrupted`, `stopped`, `unknown` as applicable). Agent ID and model may be
  additive optional fields. Sort parent before its descendants. Existing
  project-chat read gets the field if it shares the common read path. Test through
  the runtime API using a controlled provider and temporary stores. Report focused
  Go checks; skill-invocation lead owns combined suite.
- **Swift worker:** own new Subagents view/model/tests, minimum `WindowChrome.swift`
  and CallosumKit read decoder hookup. Consume the additive contract above; poll
  only while open, with cancellation and conversation scoping. Do not edit the
  composer, `AppModel.swift`, standalone or project chat view files, or hosting
  bridge unless coordinated. Run focused Swift then the full Swift suite once
  with an exclusive scratch path if another team is testing.
- **Visual follow-up worker:** after Swift integration, exclusively own
  `SubagentsPopover.swift` for the icon strip and run final Swift and isolated
  native fixture QA. Do not edit the Go read surface or shared defaults.
- **Lead:** spec and integration index docs, contract review and fixture evidence
  inspection; coordinate Go handoff and avoid shared foreground focus.
