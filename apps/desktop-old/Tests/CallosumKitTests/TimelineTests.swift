@testable import CallosumKit
import Foundation
import Testing

private let timelineJSON = #"""
{"version":1,"truncated":true,"future":"ignored","runs":[
  {"run_id":"run-3","conversation_id":"conv-b","started_at":"2026-12-20T12:00:00Z","finished_at":null,
   "status":"unfinished","live":true,"tools":true,"side_kind":"","delegated_by":"","changes":0,"unknown":0,"paths":[]},
  {"run_id":"run-2","conversation_id":"conv-a","started_at":"2026-12-20T11:00:00.5Z","finished_at":"2026-12-20T11:00:09Z",
   "status":"interrupted","live":false,"tools":true,"side_kind":"","delegated_by":"","changes":2,"unknown":1,"paths":["a b.txt","src/x.go"]},
  {"run_id":"run-1","conversation_id":"conv-a","started_at":"2026-12-20T10:00:00Z","finished_at":"2026-12-20T10:00:02Z",
   "status":"completed","live":false,"tools":false,"side_kind":"question","delegated_by":"run-0","changes":0,"unknown":0,"paths":[]}
]}
"""#

@Suite struct TimelineTests {
    @Test func decodesRunsAcrossConversationsInOrder() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["timeline"], json: timelineJSON)
        let timeline = try await Callosum(executable: tool, checkout: fixture.checkout).timeline()

        #expect(try fixture.arguments(of: "callosum") == ["read", "timeline"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        #expect(timeline.truncated)
        #expect(timeline.runs.map(\.runID) == ["run-3", "run-2", "run-1"])
        #expect(timeline.runs.map(\.conversationID) == ["conv-b", "conv-a", "conv-a"])

        let live = timeline.runs[0]
        #expect(live.isUnfinished && live.live && live.finishedAt == nil)
        let dead = timeline.runs[1]
        #expect(dead.status == "interrupted" && !dead.isUnfinished)
        #expect(dead.changes == 2 && dead.unknown == 1 && dead.paths == ["a b.txt", "src/x.go"])
        #expect(dead.startedAt == Date(timeIntervalSince1970: 1_797_764_400.5))
        let side = timeline.runs[2]
        #expect(!side.tools && side.sideKind == "question" && side.delegatedBy == "run-0")
    }

    @Test func emptyTimelineIsNotAnError() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["timeline"], json: #"{"version":1,"runs":[],"truncated":false}"#)
        let timeline = try await Callosum(executable: tool, checkout: fixture.checkout).timeline()
        #expect(timeline.runs.isEmpty && !timeline.truncated)
    }

    @Test func rejectsOtherVersionsAndMalformedOutput() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let newer = try fixture.readCommand(["timeline"], json: #"{"version":2,"runs":"changed"}"#)
        await #expect(throws: ReadError.unsupportedVersion(2)) {
            try await Callosum(executable: newer, checkout: fixture.checkout).timeline()
        }
        let broken = try fixture.readCommand(["timeline"], json: #"{"version":1,"runs":[{"run_id":3}]}"#)
        await #expect(throws: ReadError.malformedJSON) {
            try await Callosum(executable: broken, checkout: fixture.checkout).timeline()
        }
    }
}
