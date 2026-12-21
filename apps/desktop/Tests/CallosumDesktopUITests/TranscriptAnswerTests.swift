@testable import CallosumDesktopUI
import CallosumKit
import Foundation
import Testing

@Suite struct TranscriptAnswerTests {
    @Test func savedReplyPreservesExactFinalMarkdownAndHistory() throws {
        let data = Data(#"{"run_id":"r","prompt":"Ask","outcome":"completed","steering":[],"answer":"👋Checking**Done**\n","commentary_ends":[4,12],"activity":["read","internal-id"],"elapsed_ms":134987}"#.utf8)
        let saved = try JSONDecoder().decode(Turn.self, from: data)
        let answer = TranscriptAnswer(saved: saved)
        #expect(answer.title == "Worked for 2m 14s")
        #expect(answer.final == "**Done**\n")
        #expect(answer.updates == ["👋", "Checking", "Reading files", "Using tools"])
        #expect(saved.answer == "👋Checking**Done**\n")
    }

    @Test func noGuessingWhenBoundariesAreMissingOrInvalid() {
        for ends in [[], [2], [4, 3], [999]] {
            let answer = TranscriptAnswer("👋Hi", ends: ends, tools: [], elapsedMS: nil)
            #expect(answer.final == "👋Hi")
            #expect(answer.updates.isEmpty)
        }
    }

    @Test func liveStatusUsesProseOrFriendlyActivity() {
        var work = ReplyWork()
        let text = "Checking the workspace.\nrun=secret calls=4"
        #expect(work.status(text) == "Checking the workspace.")
        work.advance(after: text, tool: "grep")
        #expect(work.status(text) == "Searching the workspace")
        #expect(work.status(text + "Tool call_secret completed") == "Searching the workspace")
        #expect(work.status(text + "DEBUG: tool_calls=13") == "Searching the workspace")
        #expect(work.status(text + "Reviewing changes.") == "Reviewing changes.")
    }
}
