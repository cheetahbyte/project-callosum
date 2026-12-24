# Callosum for iPhone

Talk to the assistants of a paired computer, answer their questions and read project chats. See [the spec](../../docs/specs/0088-ios-app.md) for what it covers so far.

`phone` is the app without its interface, in Go. `native` shows its state in SwiftUI inside a [MyGo](https://github.com/egoist/mygo) window and brings back what the user does.

## Build

Needs Xcode 27, Go and Rust. The first build fetches and compiles the [mascot renderer](https://github.com/orbiq-one/bot-mascot) and adds Rust's iOS target.

```sh
apps/ios/build.sh simulator
xcrun simctl install booted apps/ios/.build/dist/ios-simulator/Callosum.app
xcrun simctl launch booted com.cheetahbyte.callosum.ios

apps/ios/build.sh device
xcrun devicectl device install app --device NAME apps/ios/.build/dist/ios-arm64/*.ipa
```

A device build is signed with a development profile that lists the device.

## Pair

The computer's host must listen on an address the phone can reach, for example its Tailscale address:

```sh
callosum host serve --listen 100.x.y.z:8443
callosum device invite iphone
```

Copy the invitation and tap **Paste** on the phone. Where the simulator has no clipboard, launch it with `SIMCTL_CHILD_CALLOSUM_INVITATION` set to the invitation.
