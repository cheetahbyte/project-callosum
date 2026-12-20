import Foundation

/// One saved run of the checkout, from `callosum read timeline`. The record
/// of the run itself comes from `Callosum.run(_:)`.
public struct TimelineRun: Sendable, Equatable, Decodable, Identifiable {
    public let runID: String
    public let conversationID: String
    public let startedAt: Date
    public let finishedAt: Date?
    /// A run outcome, a recovery disposition, `unfinished`, or `unreadable`
    /// for a run saved by a newer command.
    public let status: String
    public let live: Bool
    public let tools: Bool
    public let sideKind: String
    public let delegatedBy: String
    /// Confirmed file changes of the run.
    public let changes: Int
    /// Operations whose effect is unknown or never settled.
    public let unknown: Int
    /// Up to five of the changed paths.
    public let paths: [String]

    public var id: String { runID }

    private enum CodingKeys: String, CodingKey {
        case runID = "run_id"
        case conversationID = "conversation_id"
        case startedAt = "started_at"
        case finishedAt = "finished_at"
        case status
        case live
        case tools
        case sideKind = "side_kind"
        case delegatedBy = "delegated_by"
        case changes
        case unknown
        case paths
    }

    /// The run has no terminal outcome and nothing recorded what became of it.
    public var isUnfinished: Bool { status == "unfinished" }
    public var isUnreadable: Bool { status == "unreadable" }
}

/// The runs of the checkout across its conversations, newest first.
public struct Timeline: Sendable, Equatable, Decodable {
    public let runs: [TimelineRun]
    /// Older runs exist beyond those listed.
    public let truncated: Bool
}

extension Callosum {
    /// The saved runs of the checkout, read from the command's history, not
    /// from what this app has seen.
    public func timeline() async throws -> Timeline {
        try await read(["timeline"], as: Timeline.self)
    }
}
