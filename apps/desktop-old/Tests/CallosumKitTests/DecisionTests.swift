import CallosumKit
import Testing

@Suite struct DecisionTests {
    @Test func readsTheExactSavedDecisionInTheSelectedCheckout() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["decision", "run-check"], json: #"""
            {"version":1,"run_id":"run-check","conversation_id":"saved","available":true,"finding":"One regression","evidence":"Tests/Example.swift:42","recommendation":"Add a guard","alternative":"Leave behavior unchanged"}
            """#)
        let command = Callosum(executable: tool, checkout: fixture.checkout)
        let brief = try #require(try await command.decision(runID: "run-check", conversationID: "saved"))
        #expect(try fixture.arguments(of: "callosum") == ["read", "decision", "run-check"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        #expect(brief.finding == "One regression")
        #expect(brief.evidence == "Tests/Example.swift:42")
        #expect(brief.recommendation == "Add a guard")
        #expect(brief.alternative == "Leave behavior unchanged")
    }

    @Test(arguments: ["run", "conversation"])
    func rejectsNonExactAttribution(changed: String) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let run = changed == "run" ? "run-check-longer" : "run-check"
        let conversation = changed == "conversation" ? "saved-longer" : "saved"
        let tool = try fixture.readCommand(["decision", "run-check"], json: #"""
            {"version":1,"run_id":"\#(run)","conversation_id":"\#(conversation)","available":true,"finding":"Finding","evidence":"Evidence","recommendation":"Recommendation","alternative":"Alternative"}
            """#)
        await #expect(throws: ReadError.decisionMismatch) {
            try await Callosum(executable: tool, checkout: fixture.checkout)
                .decision(runID: "run-check", conversationID: "saved")
        }
    }

    @Test func rejectsAnUnsupportedVersionBeforeDecodingFields() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["decision", "run-check"], json: #"{"version":2}"#)
        await #expect(throws: ReadError.unsupportedVersion(2)) {
            try await Callosum(executable: tool, checkout: fixture.checkout)
                .decision(runID: "run-check", conversationID: "saved")
        }
    }

    @Test func rejectsAnAvailableDecisionWithABlankField() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["decision", "run-check"], json: #"""
            {"version":1,"run_id":"run-check","conversation_id":"saved","available":true,"finding":"Finding","evidence":"Evidence","recommendation":"Recommendation","alternative":" "}
            """#)
        await #expect(throws: ReadError.malformedJSON) {
            try await Callosum(executable: tool, checkout: fixture.checkout)
                .decision(runID: "run-check", conversationID: "saved")
        }
    }
}
