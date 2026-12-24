# Callosum desktop

The native desktop client, written in Go with [MyGo](https://github.com/egoist/mygo). It is replacing the [SwiftUI app](../desktop-old/README.md); see [the spec](../../docs/specs/0087-mygo-desktop.md) for what it covers so far.

From the repository root:

```sh
mise run dev
go test ./apps/desktop
```

`mise run dev` builds the app and the `callosum` command next to each other. The app uses `CALLOSUM_BIN` if set, then the command beside it, then `PATH`. It needs a Soma connection made with `callosum soma connect` or in the SwiftUI app.

With Rust installed, `mise run dev` also builds the pinned [bot-mascot](https://github.com/orbiq-one/bot-mascot) renderer for the animated assistants. Without it they are still drawings.

`mise run desktop:package` builds `apps/desktop/.build/Callosum.app`, signed ad hoc for this Mac, with the command and renderer inside. `mise run desktop:install` also installs it as `/Applications/Callosum.app`, or updates the one there. Quit and reopen the app afterwards. Runtimes that are already running keep the previous command until they restart. The installer refuses to replace any other app.

Settings are in `desktop.json` in your user configuration directory (`~/Library/Application Support/Callosum` on macOS). Set `CALLOSUM_DESKTOP_CONFIG` to use another file.

| Shortcut | Action |
| --- | --- |
| Cmd-N | New chat |
| Cmd-B | Show or hide the sidebar |
| Cmd-R | Refresh chats |
| Shift-Cmd-R | Show or hide Code Review |
| Return, Shift-Return | Send, add a line |
