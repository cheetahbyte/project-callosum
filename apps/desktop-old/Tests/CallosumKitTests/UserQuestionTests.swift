import CallosumKit
import Foundation
import Testing

@Suite struct UserQuestionTests {
    @Test func listsRoutedChoicesAndSendsExactlyOneAnswerOnStdin() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let bin = try fixture.script("callosum", #"""
            case "$1 $2" in
            "question list")
                printf '%s\n' '{"version":1,"questions":[{"id":"q1","conversation_id":"source","run_id":"worker","assistant":"Ada","project":"Demo","question":"Ship?","recommended":"later","reason":"More time","options":[{"id":"now","label":"Now"},{"id":"later","label":"Later","preview":"Friday"}]}]}' ;;
            "question answer") cat > "$PWD/answer.json" ;;
            *) exit 2 ;;
            esac
            """#)
        let client = Callosum(executable: bin, checkout: fixture.root)
        let question = try #require(try await client.userQuestions().first)
        #expect(question.conversationID == "source")
        #expect(question.runID == "worker")
        #expect(question.recommended == "later")
        #expect(question.options.last?.preview == "Friday")
        let path = fixture.root.appendingPathComponent("answer.json")
        try await client.answerUserQuestion(question, with: .option("later"))
        #expect(try fixture.arguments(of: "callosum") == ["question", "answer", "q1"])
        #expect(try JSONDecoder().decode([String: String].self, from: Data(contentsOf: path)) == ["option_id": "later"])
        try await client.answerUserQuestion(question, with: .custom("Tuesday\nplease"))
        #expect(try JSONDecoder().decode([String: String].self, from: Data(contentsOf: path)) == ["custom": "Tuesday\nplease"])
    }
}
