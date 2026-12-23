import Foundation

/// A saved conversation in the checkout.
public struct ConversationSummary: Sendable, Equatable, Decodable, Identifiable {
    public let id: String
    public let state: String
    public let updated: Date
}

public enum ProjectSessionOutcome: String, Sendable {
    case completed, failed, cancelled
}

/// Separate work linked to a saved project chat turn.
public struct SavedProjectSession: Sendable, Equatable, Decodable {
    public let conversationID: String
    public let runID: String
    public let outcome: String?

    private enum CodingKeys: String, CodingKey {
        case conversationID = "conversation_id", runID = "run_id", outcome
    }
}

/// An assignment a main assistant chat turn started in one of its projects.
public struct SavedProjectWork: Sendable, Equatable, Decodable {
    public let projectID: String
    public let projectName: String
    /// The checkout the work ran in.
    public let workspace: String
    public let conversationID: String
    public let runID: String
    /// completed, failed, cancelled, running or unknown.
    public let outcome: String

    private enum CodingKeys: String, CodingKey {
        case projectID = "project_id", projectName = "project_name", workspace
        case conversationID = "conversation_id", runID = "run_id", outcome
    }
}

/// One turn, with the original prompt, steering messages and answer.
public struct Turn: Sendable, Equatable, Decodable {
    public struct Steering: Sendable, Equatable, Decodable {
        public let state: String
        public let content: String
    }

    /// A file sent with the prompt, as Callosum keeps it at `path` on the
    /// computer that owns the chat. Never open the path of a personal host's file.
    public struct Attachment: Sendable, Equatable, Decodable {
        public let name: String
        public let mime: String
        public let size: Int64
        public let path: String?
        /// Whether the model was sent the image itself.
        public let image: Bool?
    }

    public let runID: String
    public let prompt: String
    public let attachments: [Attachment]?
    public let steering: [Steering]
    public let outcome: String
    public let answer: String
    /// UTF-8 byte offsets within the unmodified answer, absent in older records.
    public let commentaryEnds: [Int]?
    public let elapsedMS: Int64?
    public let activity: [String]?
    /// Outcome counts by tool and desktop action, ordered by first use.
    public struct ActivitySummary: Sendable, Equatable, Decodable {
        public let tool: String
        public let action: String?
        public let count: Int
        public let failed: Int?
        public let unknown: Int?
    }
    public let activitySummary: [ActivitySummary]?
    public let projectSession: SavedProjectSession?
    /// Work this turn of an assistant's main chat started in its projects.
    public let projectWork: [SavedProjectWork]?
    private let projectSessionReply: Bool?

    /// Session reports are assistant turns, not messages sent by the user.
    public var userMessage: String? { projectSessionReply == true ? nil : prompt }

    private enum CodingKeys: String, CodingKey {
        case runID = "run_id"
        case prompt
        case attachments
        case steering
        case outcome
        case answer, activity
        case activitySummary = "activity_summary"
        case projectSession = "project_session"
        case projectWork = "project_work"
        case projectSessionReply = "project_session_reply"
        case commentaryEnds = "commentary_ends", elapsedMS = "elapsed_ms"
    }
}

struct ConversationsView: Decodable { let conversations: [ConversationSummary] }
struct ConversationView: Decodable {
    let id: String
    let turns: [Turn]
    let subagents: [SavedSubagent]?
    let context: ContextUsage?
}
struct RunView: Decodable { let run: RunRecord }
struct ChangesView: Decodable { let changes: [PathChange] }

/// The command succeeded but its `read` response could not be used.
public enum ReadError: Error, Sendable, Equatable, LocalizedError {
    case unsupportedVersion(Int)
    case malformedJSON
    case truncatedOutput
    case assistantResultMismatch
    case decisionMismatch

    public var errorDescription: String? {
        switch self {
        case .unsupportedVersion(let version):
            "The callosum command and desktop app versions differ: the command uses read format version \(version), but the app supports version \(ReadJSON.version). Use matching versions."
        case .malformedJSON:
            "callosum read did not return valid JSON in the expected format."
        case .truncatedOutput:
            "The callosum read response was too large to load."
        case .assistantResultMismatch:
            "The conversation does not match the assistant’s recorded result."
        case .decisionMismatch:
            "The decision does not match the run and conversation recorded in the inbox."
        }
    }
}

enum ReadJSON {
    static let version = 1
    private struct Header: Decodable { let version: Int }

    static func decode<View: Decodable>(_ type: View.Type, from output: ProcessOutput, versioned: Bool = true) throws -> View {
        guard !output.stdoutTruncated else { throw ReadError.truncatedOutput }
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .custom { decoder in
            let field = try decoder.singleValueContainer()
            let text = try field.decode(String.self)
            guard let date = timestamp(text) else {
                throw DecodingError.dataCorruptedError(in: field, debugDescription: "Expected a UTC RFC 3339 timestamp")
            }
            return date
        }
        // Check the version before decoding fields that a newer schema may change.
        if versioned {
            guard let header = try? decoder.decode(Header.self, from: output.stdout) else { throw ReadError.malformedJSON }
            guard header.version == version else { throw ReadError.unsupportedVersion(header.version) }
        }
        do {
            return try decoder.decode(type, from: output.stdout)
        } catch {
            throw ReadError.malformedJSON
        }
    }

    private static func timestamp(_ text: String) -> Date? {
        // Go emits UTC with zero to nine fractional digits. Parse the fraction
        // separately so Foundation never has to interpret nanosecond text.
        guard let match = text.wholeMatch(of: /([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2})(?:\.([0-9]{1,9}))?Z/),
              let whole = try? Date(String(match.1) + "Z", strategy: .iso8601) else { return nil }
        guard let digits = match.2, let fraction = Double("0." + digits) else { return whole }
        return whole.addingTimeInterval(fraction)
    }
}
