# Conversation-first desktop (#19)

[Spec 0046](../specs/0046-conversation-first.md), isolated branches at 012d9e1; preserve in-flight model discovery on main. No new dependencies or migration. Test each behavior through the closest public API first.

1. Go: typed `read threads` runtime, history, CLI and direct tests. Worktree discovery local only, no cross-repo reads. No Swift edits.
2. Navigation: Swift CallosumKit threads adapter, AppModel and navigation tests. Expose `model.projectThreads: Loadable<[ProjectThread]>` (ProjectThread id, workspace, title, state: String, updated: Date), `model.openThread(_ thread: ProjectThread) -> Task<Void,Never>`. Select project directory automatically among usable checkouts. Preserve draft, host and stale-load protection. Sidebar renders this API separately.
3. Sidebar: SidebarView.swift, NewWorkspaceButton.swift and new sidebar views only. Project folders with indented threads, low-noise selection, no checkout rows. Supply `CheckoutMenu(model: AppModel)` for the window toolbar. Keep new checkout explicitly accessible.
4. Markdown: new Swift files for `AssistantMarkdown(_ source: String)` and tests. Native rich text with selectable content, code and tables, safe fallbacks and no dependency. Transcript calls this directly.
5. Transcript: ConversationDetail.swift and HostedRunViews.swift. Quiet layout, Markdown for local/hosted/saved answers, no permanent run IDs or counters, expandable progress, accessible details and stop. Compact composer, no change to picker internals. No edits to AppModel.
6. Window: Scenes.swift, ContentColumn.swift, Common.swift and new chrome files. Native translucent macOS materials, minimal toolbar, CheckoutMenu above, no routine diagnostics, optional inspector.
7. Proof: scripts/project-threads-smoke.py only. Two linked checkouts + child + unrelated project, real CLI using synthetic loopback. Verify root list and correct routing.
8. Integration: tie contracts together, update docs, test model-picker compatibility separately. Headless checks, Swift warnings as errors, signed app and synthetic smoke. Do not interrupt user's session or merge unrelated work.
