# 0068 — Message the assistant from the menu bar

**Status:** Accepted for implementation at the user's request · **Milestone:** M8 · #19

An assistant should be reachable without bringing its window forward. Callosum adds a menu bar item showing the assistant's silhouette as a monochrome icon. Clicking it opens a small chat: the recent messages as bubbles under the avatar and name, and a focused message field. Return sends. The avatar shows the activity and the reply streams into its bubble. The panel grows with the conversation up to a limit, then scrolls. It shows the last 30 exchanges; **Open Chat** continues in the main window.

- The panel opens centered under the icon. It grows out of the icon in about 0.3 s while the avatar drops from the menu bar into place, and closing reverses this a little faster. The icon is a chevron while the panel is open. With Reduce Motion the panel only fades. Clicking the icon again, clicking elsewhere or pressing Escape closes it.
- The panel uses the assistant's one saved conversation ([0058](0058-standalone-assistant-chats.md)): the same draft, live reply, default model and failures as the main window. It has no state of its own and changes nothing about what the main window shows.
- **Settings → General** chooses the one assistant the item stands for. The panel has no switcher. The choice is remembered on this Mac. If a local assistant is gone, the first local one is used. A paired assistant's choice includes its host. Removing the host never redirects the panel to another runtime, even if an assistant there has the same ID.
- Closing the main window keeps Callosum, and any work it runs, going while the menu bar item is shown. Quit still ends local runs and stops following hosted ones, whether or not a window is open.
- A blue badge counts that assistant's replies that finished while its chat was not in front, in the panel or an active main window. That includes reports on work the assistant started. Replies the user stopped don't count. Looking at the chat clears its count. Counts are kept in memory, so they start at zero after a relaunch; the replies themselves are saved.
- **Settings → General → Start Without Opening the Window** launches Callosum into the menu bar only, without a Dock icon or taking focus. Opening the window brings the Dock icon back. Right-clicking the item offers **Open Callosum**, **Settings…** and **Quit Callosum**.
- **Settings → General → Show in Menu Bar** removes the item. Closing the window then quits, as before.

Built-in and custom avatars use the outline and eyes from Bot Mascot’s `BotSilhouette` with the same shape as the full avatar. Missing or invalid avatars fall back to the chat silhouette. Not included: voice, a global shortcut, launch at login and system notifications. Closing the panel does not stop a reply.

## Proof

- `swift test --package-path apps/desktop-old --filter MenuBar` covers sending without changing the main window, sharing the conversation with it, the fallback when the chosen assistant is gone, ending work on quit, unread counts, and matching silhouette geometry for presets and custom avatars.
