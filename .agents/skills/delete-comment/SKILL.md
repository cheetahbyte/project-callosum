---
name: delete-comment
description: Review and remove source comments, record decisions and shrink the lint allowance.
disable-model-invocation: true
---

Run `python3 scripts/check_comments.py --list` at the repository root. Review the requested paths, or all listed locations by default. Check each group against the implementation and tests. Preserve executable directives, generated files, fixture data and released migration bytes.

- **Tautology**: the code already says it. Delete the comment.
- **Stale**: verify what superseded it, then delete it.
- **Excuse**: identify the workaround and its observable cost. Search GitHub for duplicates. File a fix with evidence and acceptance criteria when authorized; otherwise request approval. Keep the issue link in the handoff and remove the excuse once tracked.
- **Decision record**: capture the constraint, choice and consequence in the relevant `docs/adr/` record or the next numbered ADR. Delete the source prose once covered.

Format touched code and inspect the diff for changed literals or behavior. Run `python3 scripts/check_comments.py --shrink`, then rerun without flags. The lock diff must contain deletions only. Run affected tests and the checks in AGENTS.md. Report removed standalone lines separately from inline edits, remaining exceptions, ADRs and issue links.
