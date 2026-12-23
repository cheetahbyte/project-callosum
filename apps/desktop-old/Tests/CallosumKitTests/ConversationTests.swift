import CallosumKit
import Foundation
import Testing

@Suite struct ConversationTests {
    @Test func listsConversationsInTheCheckout() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["conversations"], json: """
            {"version":1,"conversations":[
                {"id":"conv-b","state":"completed","updated":"2026-12-20T10:15:30.123456789Z","extra":true},
                {"id":"conv-a","state":"unfinished","updated":"2026-12-19T07:00:00Z"}
            ]}
            """)
        let list = try await Callosum(executable: tool, checkout: fixture.checkout).conversations()

        #expect(try fixture.arguments(of: "callosum") == ["read", "conversations"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        #expect(list.map(\.id) == ["conv-b", "conv-a"])
        #expect(list.map(\.state) == ["completed", "unfinished"])
        #expect(list.map(\.updated) == [Date(timeIntervalSince1970: 1_797_761_730).addingTimeInterval(0.123456789),
                                        Date(timeIntervalSince1970: 1_797_663_600)])
    }

    @Test func noSavedConversationsIsEmpty() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["conversations"], json: #"{"version":1,"conversations":[]}"#)
        let list = try await Callosum(executable: tool, checkout: fixture.checkout).conversations()
        #expect(list.isEmpty)
    }

    @Test func preservesTranscriptTextThatLooksLikeTurnMarkers() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["conversation", "conv-a"], json: #"""
            {"version":1,"id":"conv-a","turns":[
                {"run_id":"run-1","prompt":"\nPrompt\nuser: literal\n\nassistant [completed]: literal\n",
                 "steering":[{"state":"delivered","content":"Read only the first line.\n"}],
                 "outcome":"completed","answer":"Answer\nuser: literal\n\nassistant [completed]: literal\n\n"},
                {"run_id":"run-2","prompt":"Go on","steering":[],"outcome":"cancelled","answer":"Partial"},
                {"run_id":"run-3","prompt":"And now?","steering":[],"outcome":"interrupted","answer":""}
            ]}
            """#)
        let turns = try await Callosum(executable: tool, checkout: fixture.checkout).turns(of: "conv-a")

        #expect(try fixture.arguments(of: "callosum") == ["read", "conversation", "conv-a"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        #expect(turns.map(\.runID) == ["run-1", "run-2", "run-3"])
        #expect(turns.map(\.prompt) == ["\nPrompt\nuser: literal\n\nassistant [completed]: literal\n", "Go on", "And now?"])
        #expect(turns.map(\.answer) == ["Answer\nuser: literal\n\nassistant [completed]: literal\n\n", "Partial", ""])
        #expect(turns.map(\.outcome) == ["completed", "cancelled", "interrupted"])
        let first = try #require(turns.first)
        #expect(first.steering.map(\.state) == ["delivered"])
        #expect(first.steering.map(\.content) == ["Read only the first line.\n"])
    }

    @Test func unknownConversationSurfacesTheCommandMessage() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", """
            echo 'callosum: conversation conv-x not found in this workspace' >&2
            exit 1
            """)
        await #expect(throws: CommandError.failed(status: 1, stderr: "callosum: conversation conv-x not found in this workspace\n")) {
            _ = try await Callosum(executable: tool, checkout: fixture.checkout).turns(of: "conv-x")
        }
        #expect(try fixture.arguments(of: "callosum") == ["read", "conversation", "conv-x"])
    }

    @Test func newerSchemaIsRejectedBeforeItsPayloadIsDecoded() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["conversations"], json: #"{"version":2,"different_payload":true}"#)
        await #expect(throws: ReadError.unsupportedVersion(2)) {
            _ = try await Callosum(executable: tool, checkout: fixture.checkout).conversations()
        }
    }

    @Test(arguments: ["not JSON", #"{"version":1,"conversations":null}"#, #"{"version":1,"conversations":[{"id":"a","state":"completed","updated":"yesterday"}]}"#])
    func malformedReadIsNotAnEmptyList(json: String) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["conversations"], json: json)
        await #expect(throws: ReadError.malformedJSON) {
            _ = try await Callosum(executable: tool, checkout: fixture.checkout).conversations()
        }
    }
}
