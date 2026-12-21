import CallosumKit
import Foundation
import Testing

@Suite struct ProjectAgentTests {
    @Test func readsAgentMembershipInTheSelectedDirectory() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["project-agents"], json: #"{"version":1,"agents":[{"id":"ada-id","name":"Ada"}]}"#)
        let agents = try await Callosum(executable: tool, checkout: fixture.checkout).projectAgents()
        #expect(try fixture.arguments(of: "callosum") == ["read", "project-agents"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        #expect(agents.map(\.id) == ["ada-id"])
        #expect(agents.map(\.name) == ["Ada"])
    }

    @Test func distinguishesAnEmptyListFromAnUnsupportedSchema() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["project-agents"], json: #"{"version":1,"agents":[]}"#)
        let client = Callosum(executable: tool, checkout: fixture.checkout)
        #expect(try await client.projectAgents().isEmpty)
        _ = try fixture.readCommand(["project-agents"], json: #"{"version":2,"agents":[]}"#)
        await #expect(throws: ReadError.unsupportedVersion(2)) { _ = try await client.projectAgents() }
    }
}
