import CallosumKit
import Testing

@Suite struct SubagentsReadTests {
    @Test func malformedRosterDoesNotLookLikeAValidConversationRead() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let command = try fixture.readCommand(["conversation", "conv-a"], json: #"""
        {"version":1,"id":"conv-a","turns":[],"subagents":[{"run_id":"child"}]}
        """#)
        let tool = Callosum(executable: command, checkout: fixture.checkout)

        await #expect(throws: ReadError.malformedJSON) {
            _ = try await tool.turns(of: "conv-a")
        }
    }
}

extension SubagentsReadTests {
    @Test(arguments: [#"{"version":1,"id":"conv-a","turns":[]}"#,
                      #"{"version":1,"id":"conv-a","turns":[],"subagents":[]}"#])
    func onlyAnExplicitEmptyArrayVerifiesNoDelegations(json: String) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let command = try fixture.readCommand(["conversation", "conv-a"], json: json)
        let roster = try await Callosum(executable: command, checkout: fixture.checkout).overview(of: "conv-a").subagents
        #expect(roster?.count == (json.contains("subagents") ? 0 : nil))
    }

    @Test func readsDurableBriefIdentityAndNestingInTheOwningCheckout() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let command = try fixture.readCommand(["conversation", "conv-a"], json: #"""
        {"version":1,"id":"conv-a","turns":[],"subagents":[
          {"run_id":"a","parent_run_id":"root","brief":"Check tests\nReport failures.","depth":1,"status":"running"},
          {"run_id":"b","parent_run_id":"a","brief":"Review CLI","depth":2,"status":"completed",
           "agent_id":"reviewer","model":"sol-medium"}
        ]}
        """#)
        let roster = try #require(await Callosum(executable: command, checkout: fixture.checkout).overview(of: "conv-a").subagents)
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        #expect(roster.map(\.runID) == ["a", "b"])
        #expect(roster[0].brief == "Check tests\nReport failures.")
        #expect(roster[1].parentRunID == "a")
        #expect(roster[1].depth == 2)
        #expect(roster[1].agentID == "reviewer")
        #expect(roster[1].model == "sol-medium")
        #expect(roster.map(\.status) == [.running, .completed])
    }

    @Test func rejectsARosterFromAnotherConversation() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let command = try fixture.readCommand(["conversation", "conv-a"], json: #"""
        {"version":1,"id":"conv-b","turns":[],"subagents":[]}
        """#)
        await #expect(throws: CommandError.invalidRequest("The subagent roster came from a different conversation.")) {
            _ = try await Callosum(executable: command, checkout: fixture.checkout).overview(of: "conv-a").subagents
        }
    }
}

extension SubagentsReadTests {
    @Test(arguments: zip([
        #"{"version":1,"id":"","turns":[]}"#,
        #"{"version":1,"id":"private-chat","turns":[]}"#,
        #"{"version":1,"id":"private-chat","turns":[],"subagents":[],"context":{"bytes":10,"limit":40}}"#,
    ], [AssistantChatOverview.unsaved, .saved(SavedOverview(subagents: nil, context: nil)),
        .saved(SavedOverview(subagents: [], context: ContextUsage(bytes: 10, limit: 40)))]))
    func standaloneReadsByAssistantID(json: String, expected: AssistantChatOverview) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let command = try fixture.script("callosum", """
        [ "$#" -eq 3 ] && [ "$1" = assistant ] && [ "$2" = chat-show ] && [ "$3" = helper ] || exit 2
        cat <<'JSON'
        \(json)
        JSON
        """)
        let tool = Callosum(executable: command, checkout: fixture.checkout)
        #expect(try await tool.assistantChatOverview(id: "helper") == expected)
    }
}
