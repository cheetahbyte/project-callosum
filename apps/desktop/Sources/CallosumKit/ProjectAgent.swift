import Foundation

/// A current member of the project explicitly attached to this directory.
public struct ProjectAgent: Sendable, Equatable, Decodable, Identifiable {
    public let id: String
    public let name: String
}

extension Callosum {
    public func projectAgents() async throws -> [ProjectAgent] {
        try await read(["project-agents"], as: ProjectAgentsView.self).agents
    }
}

private struct ProjectAgentsView: Decodable {
    let agents: [ProjectAgent]
}
