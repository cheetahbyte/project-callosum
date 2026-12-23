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

Still open: project-session attach/cancel by run ID across client
disconnects.

### Assistant launch and placement decisions

`start_session` and `start_work` accept optional name, upstream, model,
effort, worktree, revision, branch and machine selection. Choices apply to
work only, not the originating chat or its report. Multiple starts from
one project chat must all request isolated worktrees; a shared-checkout
start remains exclusive. Main chat may start one assignment per project
per turn; isolated assignments from different turns may overlap.

Machine selectors are `local`, `development`, `testing`, or an exact
`COMPUTER/WORKSPACE` pair. Roles are persistent, runtime-wide user
preferences, only used when explicitly selected. A paired target supplies
work tools for its advertised workspace; history remains on the owning
runtime. A missing preference or target refuses the start; never switch to
local tools. Remote Git provisioning is not supported. Machine selection applies to the
initial assignment only; later turns do not inherit it.

CLI: `callosum project machine testing COMPUTER/WORKSPACE` saves a role;
`callosum project machine testing` reads it; append `--clear` to remove it.
Select it with `callosum project assign --machine testing ASSISTANT TASK`
or ask the assistant to use `testing` when it starts work.

Direct tests verify overlapping isolated assignments, durable replies for
both after reload, and execution on a genuinely paired Computer from a
saved role. An unavailable target refuses before assignment inference.
