# 0068 — Message the assistant from the menu bar

**Status:** Accepted for implementation at the user's request · **Milestone:** M8 · #19

An assistant should be reachable without bringing its window forward. Callosum adds a menu bar item showing the assistant's silhouette as a monochrome icon. Clicking it opens a small chat: the recent messages as bubbles under the avatar and name, and a focused message field. Return sends. The avatar shows the activity and the reply streams into its bubble. The panel grows with the conversation up to a limit, then scrolls. It shows the last 30 exchanges; **Open Chat** continues in the main window.

- The panel opens centered under the icon, without bringing the main window forward. The icon is a chevron on a light pill while the panel is open. The panel is the system's Liquid Glass, with a tint that keeps text readable over any window. In the MyGo app it is as tall as the latest exchange, up to a limit; earlier messages are above it and blur as they scroll under the face. It grows out of the icon while the avatar turns from the outline into its colors and drops into place, and closing reverses this. The MyGo app follows the timing measured from the Codex app's menu bar chat (`apps/desktop/flight.go`). With Reduce Motion the panel only fades. A click on the icon always closes an open panel, however short the tap. Clicking the icon again, clicking elsewhere or pressing Escape closes it.
- The panel uses the assistant's one saved conversation ([0058](0058-standalone-assistant-chats.md)): the same draft, live reply, default model and failures as the main window. It has no state of its own and changes nothing about what the main window shows.
- **Settings → General** chooses the one assistant the item stands for. The panel has no switcher. The choice is remembered on this Mac. If a local assistant is gone, the first local one is used. A paired assistant's choice includes its host. Removing the host never redirects the panel to another runtime, even if an assistant there has the same ID.
- Closing the main window keeps Callosum, and any work it runs, going while the menu bar item is shown. Quitting the MyGo app leaves runs going on their host ([0085](0085-background-chats.md)); quitting the SwiftUI app ends local ones.
- A blue badge counts that assistant's replies that finished while its chat was not in front, in the panel or an active main window. That includes reports on work the assistant started. Replies the user stopped don't count. Looking at the chat clears its count. The MyGo app remembers the last reply seen, so its counts survive a relaunch. The SwiftUI app starts at zero.
- **Settings → General → Start Without Opening the Window** launches Callosum into the menu bar only, without a Dock icon or taking focus. Opening the window brings the Dock icon back. Right-clicking the item offers **Open Callosum**, **Settings…** and **Quit Callosum**.
- **Settings → General → Show in Menu Bar** removes the item. Closing the window then quits, as before.

Built-in and custom avatars use the outline and eyes from Bot Mascot’s `BotSilhouette` with the same shape as the full avatar. Missing or invalid avatars fall back to the chat silhouette. Not included: voice, a global shortcut, launch at login and system notifications. Closing the panel does not stop a reply.

The MyGo app takes over these settings of the SwiftUI app once. A waiting question ([0082](0082-ask-user.md)) shows in its panel too.

## Proof

- `go test ./apps/desktop -run 'MenuBar|Tray|Panel'` covers the MyGo app: the timing of the animation, sharing the conversation without changing the main window, stopping, unread counts, a missing hosted assistant, settings after a relaunch, and the icon.
- `swift test --package-path apps/desktop-old --filter MenuBar` covers sending without changing the main window, sharing the conversation with it, the fallback when the chosen assistant is gone, ending work on quit, unread counts, and matching silhouette geometry for presets and custom avatars.
