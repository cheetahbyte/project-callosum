# 0089 — Desktop navigation

Proposed extension to [the desktop](0087-mygo-desktop.md), M8, #19. The reference is the Mac app in Codex mode inspected on December 24: search spans chats, actions and project files, and activity is reachable without leaving the conversation.

- Open search from the keyboard, choose a chat or action, or find a local project file by name. Escape returns to the draft without submitting. Chat and action results must not wait on disk access.
- File results are local to the selected Git workspace. List tracked and non-ignored untracked paths, not contents. Bound the work and ignore late results after switching projects. Reveal in Finder without opening or attaching. Without a local checkout, search still works for chats and actions.
- Keep an attachment and skill menu beside the draft. Selecting a skill must keep existing text. Show active work in the sidebar and keep review scoped to the current checkout.
- A new chat gives the message a row above the controls. In a chat the composer is one row until the text wraps, and stays tall until the draft is empty.
- Name the files an answer wrote under it, live and after a reload, and lead from there to the uncommitted changes. Do not show line counts for one answer: they are not recorded.
- A finished answer sums its steps up in one line that opens into the single steps. Commentary stays out of it.
- Start a chat outside any project, from Recents, the project menu or the command palette. These chats share one private folder, `chats` in the data directory, rather than the home directory, because a chat may change its folder without asking. They are listed under Recents and have no code review.
- Sum a saved chat of this Mac up beside it: the uncommitted changes of its folder and the files sent in it. The summary is a column while the window has room, else its button opens it over the chat. Hiding it is remembered.
- Keep tabs beside each chat, for its changes and for terminals. A terminal is the user's own login shell in the folder of the chat, not a tool of the agent: nothing in it reaches a model. It runs until its tab or the app closes, also while another chat is shown, and is not restored.

Check with two local projects, an ignored file and an unsent draft. Switch projects, verify the old paths disappear, open and dismiss search, pick a skill, add and remove a file, and toggle activity and review. No new model requests, permissions, remote file browsing or persistent search index.
