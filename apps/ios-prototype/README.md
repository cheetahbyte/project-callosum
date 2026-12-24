# Callosum iOS prototype

A throwaway design mock: chats with assistants, in SwiftUI inside a MyGo window. All chats are made up (`messenger/sample.go`), and nothing reaches a runtime. With Xcode 27 and SimSlim, from this directory:

```sh
simslim list
udid='replace with the simulator UDID'
simslim boot "$udid"
go run github.com/egoist/mygo/cmd/mygo build -platform ios/simulator
xcrun simctl install "$udid" dist/ios-simulator/*.app
xcrun simctl launch "$udid" dev.callosum.iosdemo
```

Add `-open ada` to the last command to start in a chat, or `-filter waiting` to start in a tab. Answer a question to see the chat work, reply and leave **Waiting**.

`resources/mascots` holds 40 frames per state, 256 pixels each in rows of eight, rendered on a Mac with [bot-mascot](https://github.com/orbiq-one/bot-mascot).
