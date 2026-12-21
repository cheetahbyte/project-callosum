import CallosumKit
import Foundation
import Testing

@Suite struct ProjectAgentChatTests {
    @Test func listsAgentsAcrossProjectsWithoutASelectedWorkspace() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let bin = try fixture.readCommand(["project-agent-chats"], json: #"{"version":1,"agents":[{"project_id":"one","project_name":"First","id":"ada","name":"Ada","workspace":"/one","conversation_id":"saved"},{"project_id":"two","project_name":"Second","id":"ada","name":"Ada","workspace":"/two"}]}"#)
        let client = Callosum(executable: bin, checkout: fixture.root)
        let agents = try await client.projectAgentChats()
        #expect(Set(agents.map(\.id)).count == 2)
        #expect(agents.map(\.projectName) == ["First", "Second"])
        #expect(agents.map(\.workspace) == ["/one", "/two"])
        #expect(agents.map(\.conversationID) == ["saved", nil])
        #expect(try fixture.directory(of: "callosum") == fixture.root.path)
        _ = try fixture.readCommand(["project-agent-chats"], json: #"{"version":2,"agents":[]}"#)
        await #expect(throws: ReadError.unsupportedVersion(2)) { _ = try await client.projectAgentChats() }
    }

    @Test func sendsChatAndAssignmentsAsSeparateStreamingCommands() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let bin = try fixture.script("callosum", #"""
            printf 'conversation=conv-new run=run-1\n' >&2
            printf 'Hello'
            """#)
        let client = Callosum(executable: bin, checkout: fixture.checkout)
        let prompt = "- literal; $HOME\nsecond line"
        let chat = try client.projectChat(id: "chat-1", agent: "Ada", message: prompt)
        var events: [FollowUpEvent] = []
        for await event in chat.events { events.append(event) }
        #expect(events.contains { if case .progress(let p) = $0 { p.kind == .accepted && p.fields["conversation"] == "conv-new" } else { false } })
        #expect(events.contains(.answer("Hello")))
        #expect(events.last == .exit(0))
        #expect(try fixture.arguments(of: "callosum") == ["project", "chat", "--id", "chat-1", "Ada", prompt])
        let assignment = try client.assignProjectWork(id: "assign-1", agent: "Ada", instructions: prompt)
        for await _ in assignment.events {}
        #expect(try fixture.arguments(of: "callosum") == ["project", "assign", "--id", "assign-1", "Ada", prompt])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
    }
}
