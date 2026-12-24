@testable import CallosumDesktopUI
import CallosumKit
import Foundation
import Testing

@Suite struct TranscriptDatesTests {
    private func timeline(_ runs: [(String, Int)]) throws -> Timeline {
        let items = runs.map { id, start in
            #"{"run_id":"\#(id)","conversation_id":"c","started_at":\#(start),"finished_at":null,"status":"completed","live":false,"tools":true,"side_kind":"","delegated_by":"","changes":0,"unknown":0,"paths":[]}"#
        }
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .secondsSince1970
        return try decoder.decode(Timeline.self, from: Data(#"{"truncated":false,"runs":[\#(items.joined(separator: ","))]}"#.utf8))
    }

    @Test func theFirstMessageAndThoseAfterAPauseAreDated() throws {
        let timeline = try timeline([("d", 9000), ("c", 5000), ("b", 1300), ("a", 1000)])
        let shown = TranscriptDates.shown(["a", "b", "c", "d"], in: timeline)
        #expect(shown.mapValues(\.timeIntervalSince1970) == [0: 1000, 2: 5000, 3: 9000])
    }

    @Test func runsWithoutAKnownStartAreNotDated() throws {
        let timeline = try timeline([("b", 1000)])
        #expect(TranscriptDates.shown([nil, "missing", "b"], in: timeline).keys.sorted() == [2])
        #expect(TranscriptDates.shown(["b"], in: nil).isEmpty)
    }
}
