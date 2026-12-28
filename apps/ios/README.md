# Callosum for iPhone

Talk to the assistants of a paired computer, answer their questions and read project chats. See [the spec](../../docs/specs/0011-clients.md#iphone-app-0088) for what it covers so far.

`phone` is the app without its interface, in Go. `native` shows its state in SwiftUI inside a [MyGo](https://github.com/egoist/mygo) window and brings back what the user does.

## Build

Needs Xcode 27, Go and Rust. The first build fetches and compiles the [mascot renderer](https://github.com/orbiq-one/bot-mascot) and adds Rust's iOS target.

```sh
apps/ios/build.sh simulator
xcrun simctl install booted apps/ios/.build/dist/ios-simulator/Callosum.app
xcrun simctl launch booted one.orbiq.callosum.ios

apps/ios/build.sh device
xcrun devicectl device install app --device NAME apps/ios/.build/dist/ios-arm64/*.ipa
```

A device build is signed with a development profile that lists the device.

## Release

Double-click `scripts/release-ios.command`, or run `mise run ios:release`, to build a commit and upload it to TestFlight. `mise run ios:release -- --check` stops before the upload. Xcode needs an account of the team in its settings and makes the certificate and profile itself. Each upload gets a build number of its own; raise `version` in `mygo.json` for a new version.

Testers get nothing before you add the build to a group under **TestFlight** in App Store Connect. People of the team get it at once. Others need Apple's beta review first. They also need a computer with Callosum to pair with, whose host knows [the routes for phones](../../internal/hosted/wire/threads.go).

## Pair

The computer's host must listen on an address the phone can reach, for example its Tailscale address:

```sh
callosum host serve --listen 100.x.y.z:8443
callosum device invite iphone
```

Copy the invitation and tap **Paste** on the phone. Where the simulator has no clipboard, launch it with `SIMCTL_CHILD_CALLOSUM_INVITATION` set to the invitation.
