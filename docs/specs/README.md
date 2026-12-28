# Capability specifications

The former 95 numbered specs were consolidated into 11 domain specs. Original numbers are kept in section headings and cross-references for continuity.

The SwiftUI app (`apps/desktop-old`) and its scripts were removed on 2026-12-24; sections citing it are historical records (last commit with that code: `24b8e3f`).

## Consolidated specs

- [0001 — Execution, live control and recovery](0001-execution-and-recovery.md) (former 0001, 0002, 0003, 0010, 0012, 0013, 0014, 0026, 0082, 0084, 0090, 0093)
- [0002 — Configuration, models, guidance and skills](0002-configuration-and-models.md) (former 0024, 0027, 0028, 0044, 0045, 0080)
- [0003 — Tools, MCP integrations and attachments](0003-tools-and-integrations.md) (former 0004, 0029, 0030, 0056, 0069, 0098)
- [0004 — Storage, work history and context](0004-storage-and-context.md) (former 0006, 0007, 0008, 0009, 0011, 0025, 0032, 0034, 0094)
- [0005 — Terminal client](0005-terminal.md) (former 0005, 0020, 0033)
- [0006 — Automation, background jobs and event triggers](0006-automation-and-jobs.md) (former 0015, 0031, 0047, 0095)
- [0007 — Hosting, connectivity and runtime supervision](0007-hosting-and-connectivity.md) (former 0016, 0017, 0040, 0071, 0072, 0073, 0074, 0078, 0079, 0085, 0086)
- [0008 — Computers and workspaces](0008-computers-and-workspaces.md) (former 0018, 0023, 0035, 0075, 0077, 0091, 0097)
- [0009 — Persistent assistants](0009-assistants.md) (former 0021, 0037, 0038, 0041, 0042, 0055, 0057, 0058, 0059, 0061, 0062, 0070)
- [0010 — Projects and coding sessions](0010-projects-and-sessions.md) (former 0036, 0046, 0048, 0050, 0051, 0053, 0054, 0081, 0083, 0096)
- [0011 — Desktop and mobile clients](0011-clients.md) (former 0022, 0039, 0043, 0049, 0052, 0060, 0065, 0066, 0067, 0068, 0076, 0087, 0088, 0089, 0092)

## Workflow

1. Read the relevant [decisions](../adr/) and [research](../research/). Investigate missing evidence in the owning source, including failure tests and reversals. Cite the revision. Do not copy code without checking provenance.
2. Add or update the relevant domain spec with a **Proposed** section for the smallest end-to-end behavior. Describe the user outcome, constraints, visible progress, failure and cancellation behavior, non-goals and reproducible acceptance checks. Link evidence instead of repeating it.
3. Ask only about consequential unresolved choices. Give a recommendation and a concrete example where the alternatives differ. Record the resolution before marking the spec **Accepted**. A draft is not approval.
4. Split accepted work into independently verifiable slices. For a multi-agent change, record file ownership, dependencies and checks in `docs/plans/` before dispatch. Avoid parallel edits to the same contract.
5. Implement a behavior with a failing test first, verify the integrated result, then update the spec with the proof. Keep paid model evaluations separate from local checks. Record meaningful divergences rather than silently changing the contract.

Specs describe behavior, not package layouts. Keep the planning horizon to the [current milestone](../roadmap.md).
