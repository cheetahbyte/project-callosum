import Foundation

/// A top-level conversation in its original checkout, from `callosum read threads`.
public struct ProjectThread: Sendable, Equatable, Decodable, Identifiable {
    public let id: String
    public let workspace: String
    public let title: String
    public let state: String
    public let updated: Date
}

extension Callosum {
    /// Saved top-level conversations across this project's checkouts, newest first.
    public func threads() async throws -> [ProjectThread] {
        try await read(["threads"], as: ThreadsView.self).threads
    }
}

private struct ThreadsView: Decodable {
    let threads: [ProjectThread]
}
