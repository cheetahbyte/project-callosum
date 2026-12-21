import CallosumKit
import Foundation
import Testing

@Suite struct InboxTests {
    @Test func readsLatestWorkInWireOrderFromTheSelectedCheckout() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["inbox"], json: #"""
            {"version":1,"items":[
              {"assistant_id":"a2","assistant_name":"builds","responsibility_id":"r2","trigger_id":"t2","triggered":"2026-12-20T10:15:30.5Z","run_id":"","conversation_id":"","outcome":"not_accepted","live":false},
              {"assistant_id":"a1","assistant_name":"tests","responsibility_id":"r1","trigger_id":"t1","triggered":"2026-12-20T10:15:30Z","run_id":"run-1","conversation_id":"conv-1","outcome":"completed","live":false},
              {"assistant_id":"a2","assistant_name":"builds","responsibility_id":"r3","trigger_id":"t3","triggered":"2026-12-20T10:15:30Z","run_id":"run-3","conversation_id":"conv-3","outcome":"unfinished","live":true}
            ]}
            """#)
        let items = try await Callosum(executable: tool, checkout: fixture.checkout).inbox()

        #expect(try fixture.arguments(of: "callosum") == ["read", "inbox"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        #expect(items.map(\.id) == ["t2", "t1", "t3"])
        #expect(items.map(\.assistantID) == ["a2", "a1", "a2"])
        #expect(items.map(\.assistantName) == ["builds", "tests", "builds"])
        #expect(items.map(\.responsibilityID) == ["r2", "r1", "r3"])
        #expect(items.map(\.runID) == ["", "run-1", "run-3"])
        #expect(items.map(\.conversationID) == ["", "conv-1", "conv-3"])
        #expect(items.map(\.outcome) == ["not_accepted", "completed", "unfinished"])
        #expect(items.map(\.live) == [false, false, true])
        #expect(items.first?.triggered == Date(timeIntervalSince1970: 1_797_761_730.5))
    }

    @Test func emptyInboxIsNotAnError() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["inbox"], json: #"{"version":1,"items":[]}"#)
        #expect(try await Callosum(executable: tool, checkout: fixture.checkout).inbox().isEmpty)
    }

    @Test func rejectsAnUnsupportedInboxVersion() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["inbox"], json: #"{"version":2,"items":[]}"#)
        await #expect(throws: ReadError.unsupportedVersion(2)) {
            _ = try await Callosum(executable: tool, checkout: fixture.checkout).inbox()
        }
    }
}
