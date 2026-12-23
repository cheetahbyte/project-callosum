# 0081 — Configure project work sessions

**Status:** Proposed · Extends [0051](0051-project-chat-session-starts.md).

CLI audit at `999d2b1`: `project assign` already accepts `--upstream`,
`--model` and `--effort`, streams foreground work, and saves assignment
history. Separate `workspace create` and `project attach` can set up
parallel work manually. `steer` targets a live run from its checkout;
interrupt cancels foreground work. `host attach/status/cancel` address
host-owned runs, not arbitrary foreground assignments. Neither branch
selection nor worktree provisioning was part of assignment admission.

An assignment can request a new isolated worktree (`--worktree`) based on
`HEAD` or an explicit revision (`--revision`), optionally creating a new
branch (`--branch`). It stays in the same project and does not switch the
source checkout or overwrite an existing branch. Without placement options
an assignment uses the current checkout; its exclusive writer still applies.
`--name` overrides the title in `read threads` without changing the saved
task. Read the project to find the work's checkout; use that checkout for steering
and history. Interrupt the owning foreground process to cancel. New worktrees
are retained for inspection and manual cleanup, including failed launches.

Decision: compose workspace provisioning with ordinary assignment admission,
not a second session scheduler. This preserves project history and the writer
per checkout, at the cost of retaining a checkout if later admission fails.
A named branch must be new; pass an existing branch as the revision when
starting a detached worktree. Request IDs continue to prevent repeat work.

Acceptance: start an isolated assignment while the source writer is busy;
verify project attribution, isolated files and that a second assignment in
the busy source is refused without inference. Exercise the same path via CLI.

Evidence: `TestProjectAssignmentPlacementWorksWhileSourceIsBusy` and
`TestProjectAssignmentCLIIsolatesWorkAndRefusesBusySource` exercise the
assignment seam using real Git and history with a scripted model. The direct
test also verifies a named branch, file isolation, the reloaded title and
request deduplication.

Still open: placement choices for assistant-initiated work; project-session
attach/cancel by run ID across client disconnects; paired Computer placement
and persistent development/testing preferences. The existing remote Computer
tool target is not a replacement for placing the session's local checkout.
