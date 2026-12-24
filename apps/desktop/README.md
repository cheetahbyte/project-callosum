# Callosum desktop

The native desktop client, written in Go with [MyGo](https://github.com/egoist/mygo). It is replacing the [SwiftUI app](../desktop-old/README.md); see [the spec](../../docs/specs/0087-mygo-desktop.md) for what it covers so far.

From the repository root:

```sh
mise run dev
go test ./apps/desktop
```

`mise run dev` builds the app and the `callosum` command next to each other. The app uses `CALLOSUM_BIN` if set, then the command beside it, then `PATH`. Connect it to Soma in **Settings → Account**.

With Rust installed, `mise run dev` also builds the pinned [bot-mascot](https://github.com/orbiq-one/bot-mascot) renderer for the animated assistants. Without it they are still drawings.

`mise run desktop:package` builds `apps/desktop/.build/Callosum.app`, with the command and renderer inside. It is signed with `CALLOSUM_DESKTOP_SIGN_IDENTITY`, else an Apple Development certificate, else ad hoc. With an ad hoc signature, macOS asks for the credentials of paired hosts again after every update. `mise run desktop:install` also installs it as `/Applications/Callosum.app`, or updates the one there. Quit and reopen the app afterwards. Runtimes that are already running keep the previous command until they restart. The installer refuses to replace any other app.

The menu bar item opens the chat of the assistant chosen in **Settings → General**. While it is shown, closing the window keeps Callosum running; quit with Cmd-Q or by right-clicking the item.

## Releases

A release is signed with the Developer ID and notarized, and later releases reach it through its own updater. A copy from `desktop:install` has no updater: install the disk image of a release once to switch.

To set up a Mac for releasing, double-click `scripts/setup-desktop-release.command` or run `mise run desktop:release:setup`. It opens the pages you need, keeps the keys in the Keychain, checks them, and offers to publish the version in `mygo.json`. Running it again skips what works. It needs the first two of these and sets up the others:

- The Developer ID certificate in the Keychain, and Rust and Xcode as above.
- The update key in `~/Library/Application Support/mygo/update-keys/mygo-update.key`. Thesio uses the same one. Keep a copy elsewhere: installed apps accept only updates signed with it.
- The notary login: `xcrun notarytool store-credentials notary --key AuthKey_KEYID.p8 --key-id KEYID --issuer ISSUER`.
- The address `downloads.orbiq.one`, connected to the R2 bucket `downloads`.
- The upload key: an R2 API token for **Object Read & Write** on the bucket `downloads` only. Keep it in the Keychain with `security add-generic-password -s callosum-release-r2 -a ACCESS_KEY_ID -w`, which asks for the secret access key.

For each release, raise `version` in `mygo.json`, describe it under the same version in `CHANGELOG.md`, and commit. Then:

```sh
mise run desktop:release -- -skip-notarize   # a trial build, nothing is uploaded
mise run desktop:release -- --publish        # build, notarize and publish
```

Publishing asks for the version first, because it offers the update to every installed copy at once. A published version cannot be replaced; publish a higher one instead. Releases are in the R2 bucket `downloads` under `callosum/`, served from `https://downloads.orbiq.one/callosum`. New users install the disk image from there, `callosum-X.Y.Z-arm64.dmg`. The build is in `apps/desktop/.build/darwin-arm64`.

## Settings file

Settings are in `desktop.json` in your user configuration directory (`~/Library/Application Support/Callosum` on macOS). Set `CALLOSUM_DESKTOP_CONFIG` to use another file.

| Shortcut | Action |
| --- | --- |
| Cmd-N | New chat |
| Cmd-Comma | Settings |
| Cmd-B | Show or hide the sidebar |
| Cmd-R | Refresh chats |
| Shift-Cmd-R | Show or hide Code Review |
| Return, Shift-Return | Send, add a line |
