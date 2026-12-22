import Foundation

/// A usable, unshadowed skill from the runtime's offline catalog. Bodies are never read by the client.
public struct SkillSummary: Decodable, Equatable, Sendable, Identifiable {
    public enum Source: String, Decodable, Sendable {
        case user, project
    }

    public let name: String
    public let source: Source
    public let description: String
    public var id: String { name }
}

extension Callosum {
    public func skills(userOnly: Bool = false) async throws -> [SkillSummary] {
        let arguments = userOnly ? ["skills", "--user-only"] : ["skills"]
        return try await read(arguments, as: SkillsView.self).skills
    }
}

private struct SkillsView: Decodable {
    let skills: [SkillSummary]
}
