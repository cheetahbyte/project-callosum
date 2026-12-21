# Proactive session replies — 0054

Runtime worker owns Go implementation and direct tests under internal/. Deliver the result, persist a tool-free assistant reply, expose it as a turn with empty prompt and `project_session_reply: true`. Verify with scripted model and race tests. Do not merge the reply into the original CLI stdout. The local process stays alive through reporting.

Coordinator owns cmd/, desktop, docs and combined verification. Reload on monitored process exit (after the completion event), preserving drafts and conversation selection. Test CLI progress, automatic saved reply, and desktop presentation independently. Review duplicate starts, failure, cancellation, and chat concurrency. Do not stage or commit.
