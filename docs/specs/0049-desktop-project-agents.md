# 0049 — Project Agents in the sidebar

**Status:** Accepted · **Milestone:** M8 · Follow-up to [#18](https://github.com/cheetahbyte/project-callosum/issues/18) and [#19](https://github.com/cheetahbyte/project-callosum/issues/19)

Show a read-only **Project Agents** section above **Projects** for the selected project directory. Each header collapses independently without changing the selected chat or checkout. Load on selection and on expanding Project Agents again. Show empty, loading and unavailable states separately. Setup, takeover, sending as an agent and automatic host startup are out of scope.

`callosum read project-agents` in the selected directory returns version 1 JSON with `agents` entries containing `id` and `name`. It lists only current members of the explicitly attached project, not all assistants or work history. An unattached directory returns an empty list. No model or host is required. Proof: runtime membership tests and desktop helper tests for command scope and decoding.
