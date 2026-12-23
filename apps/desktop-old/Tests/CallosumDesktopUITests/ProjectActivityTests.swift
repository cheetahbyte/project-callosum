@testable import CallosumDesktopUI
import CallosumKit
import Foundation
import Testing

@MainActor
@Suite struct ProjectActivityTests {
    /// The work a chat hands off is a run of its own, followed and stopped as such.
    @Test func aSeparateSessionShowsItsOwnWorkAndCanBeStopped() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let workspace = fixture.checkout.path
        let tool = try fixture.script("callosum", #"""
            if [ "$1" = read ] && [ "$2" = project-agent-chats ]; then
              echo '{"version":1,"agents":[{"project_id":"p","project_name":"P","id":"a","name":"ada","workspace":"\#(workspace)","conversation_id":null}]}'
              exit 0
            fi
            if [ "$1" = read ]; then echo '{"version":1,"id":"chat","turns":[]}'; exit 0; fi
            trap 'exit 130' INT
            cat >&2 <<'EOF'
            conversation=chat run=source
            activity {"version":1,"run":"source","operation":{"id":"s1","tool":"read","phase":"finished","outcome":"ok","path":"a"}}
            run=source outcome=completed partial=false
            project_session=work run=session source_run=source
            activity {"version":1,"run":"session","operation":{"id":"w1","tool":"shell","phase":"running","command":"make check","stdout":"ok 1\n"}}
            EOF
            while :; do sleep 0.02; done
            """#)
        let chats = ProjectAgentChatsModel()
        await chats.reload(executable: tool).value
        await chats.open(try #require(chats.entries.value?.first)).value
        let chat = try #require(chats.selected)
        chat.draft = "Check it"
        let sending = chat.send()
        let deadline = ContinuousClock.now + .seconds(15)
        while chat.monitoredWork(runID: "session")?.work.runningOperation == nil, ContinuousClock.now < deadline {
            try await Task.sleep(for: .milliseconds(10))
        }
        let live = try #require(chats.monitor(runID: "session", checkout: workspace)?.monitoredWork(runID: "session"))
        #expect(live.work.operations.map(\.command) == ["make check"])
        chat.stopMonitoredWork(runID: "session")
        #expect(chat.monitoredWork(runID: "session")?.stopRequested == true)
        await sending.value
        #expect(chat.monitoredWork(runID: "session") == nil)
        #expect(chat.workSession(for: "source")?.work.operations.first?.state == .unconfirmed)
    }
}
