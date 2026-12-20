import Foundation

/// The work history of one run, from `callosum read run RUN_ID`.
public struct RunRecord: Sendable, Equatable, Decodable {
    public struct LegacyGrant: Sendable, Equatable, Decodable {
        public let id: String
        public let mode: String
        public let scope: String
        public let root: String
        public let bounded: Bool
    }

    public struct Request: Sendable, Equatable, Decodable {
        public let id: String
        public let number: Int
        public let outcome: String
        public let upstream: String
        public let finishReason: String
        public let inputTokens: Int64?
        public let outputTokens: Int64?
        public let cacheRead: Int64?
        public let cacheWrite: Int64?

        private enum CodingKeys: String, CodingKey {
            case id
            case number
            case outcome
            case upstream
            case finishReason = "finish_reason"
            case inputTokens = "input_tokens"
            case outputTokens = "output_tokens"
            case cacheRead = "cache_read"
            case cacheWrite = "cache_write"
        }
    }

    public struct Operation: Sendable, Equatable, Decodable {
        public let id: String
        public let requestID: String
        public let callID: String
        public let tool: String
        public let decision: String
        public let outcome: String
        public let effect: String
        public let shellStatus: String
        public let exitCode: Int?

        private enum CodingKeys: String, CodingKey {
            case id
            case requestID = "request_id"
            case callID = "call_id"
            case tool
            case decision
            case outcome
            case effect
            case shellStatus = "shell_status"
            case exitCode = "exit_code"
        }

        /// The operation may or may not have taken effect.
        public var isEffectUnknown: Bool { effect == "unknown" }
    }

    public struct Change: Sendable, Equatable, Decodable {
        public let operationID: String
        public let path: String
        public let created: Bool
        public let before: FileDigest?
        public let after: FileDigest

        private enum CodingKeys: String, CodingKey {
            case operationID = "operation_id"
            case path
            case created
            case before
            case after
        }
    }

    public struct Call: Sendable, Equatable, Decodable {
        public let position: Int
        public let callID: String
        public let tool: String
        public let state: String
        public let operationID: String
        public let path: String

        private enum CodingKeys: String, CodingKey {
            case position
            case callID = "call_id"
            case tool
            case state
            case operationID = "operation_id"
            case path
        }
    }

    public struct Steering: Sendable, Equatable, Decodable {
        public let id: String
        public let state: String
        public let requestID: String

        private enum CodingKeys: String, CodingKey {
            case id
            case state
            case requestID = "request_id"
        }
    }

    public struct Child: Sendable, Equatable, Decodable {
        public let runID: String
        public let depth: Int
        public let outcome: String
        public let notice: String

        private enum CodingKeys: String, CodingKey {
            case runID = "run_id"
            case depth
            case outcome
            case notice
        }
    }

    public struct Recovery: Sendable, Equatable, Decodable {
        public let disposition: String
        public let confirmed: Int
        public let unknown: Int
        public let notStarted: Int

        private enum CodingKeys: String, CodingKey {
            case disposition
            case confirmed
            case unknown
            case notStarted = "not_started"
        }
    }

    public let runID: String
    public let conversationID: String
    public let state: String
    public let outcome: String
    public let live: Bool
    public let initiator: String
    public let workspace: String
    public let provider: String
    public let upstream: String
    public let model: String
    public let startedAt: Date
    public let finishedAt: Date?
    public let tools: Bool
    public let retained: Bool
    public let followsRunID: String
    public let sideOf: String
    public let sideKind: String
    public let handoffOf: String
    public let delegatedBy: String
    public let depth: Int
    public let legacyGrant: LegacyGrant?
    public let requests: [Request]
    public let operations: [Operation]
    public let changes: [Change]
    public let calls: [Call]
    public let steering: [Steering]
    public let children: [Child]
    public let recovery: Recovery?

    private enum CodingKeys: String, CodingKey {
        case runID = "run_id"
        case conversationID = "conversation_id"
        case state
        case outcome
        case live
        case initiator
        case workspace
        case provider
        case upstream
        case model
        case startedAt = "started_at"
        case finishedAt = "finished_at"
        case tools
        case retained
        case followsRunID = "follows_run_id"
        case sideOf = "side_of"
        case sideKind = "side_kind"
        case handoffOf = "handoff_of"
        case delegatedBy = "delegated_by"
        case depth
        case legacyGrant = "legacy_grant"
        case requests
        case operations
        case changes
        case calls
        case steering
        case children
        case recovery
    }

    public var isIncomplete: Bool { outcome.isEmpty && recovery == nil && !live }

    /// The recorded outcome, recovery disposition or status of an unfinished run.
    public var status: String {
        if !outcome.isEmpty { return outcome }
        if let recovery { return recovery.disposition }
        return live ? "live" : "incomplete record"
    }
}

public struct FileDigest: Sendable, Equatable, Decodable {
    public let sha256: String
    public let size: Int64
}

/// A recorded change to the requested file, from `callosum read changes PATH`.
public struct PathChange: Sendable, Equatable, Decodable, Identifiable {
    public let runID: String
    public let conversationID: String
    public let operationID: String
    public let created: Bool
    public let after: FileDigest
    public let at: Date

    private enum CodingKeys: String, CodingKey {
        case runID = "run_id"
        case conversationID = "conversation_id"
        case operationID = "operation_id"
        case created
        case after
        case at
    }

    public var id: String { operationID }
}
