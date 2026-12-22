import Foundation

/// One durable delegation in a conversation read, in parent-before-child order.
package struct SavedSubagent: Sendable, Equatable, Decodable, Identifiable {
    package enum Status: String, Sendable, Decodable {
        case running, completed, failed, cancelled, interrupted, stopped, unknown

        package init(from decoder: any Decoder) throws {
            let raw = try decoder.singleValueContainer().decode(String.self)
            self = Self(rawValue: raw) ?? .unknown
        }
    }

    package let runID: String
    package let parentRunID: String
    /// Nil from a command that does not name its delegates.
    package let name: String?
    package let brief: String
    package let depth: Int
    package let status: Status
    package let agentID: String?
    package let model: String?
    package var id: String { runID }

    private enum CodingKeys: String, CodingKey {
        case runID = "run_id", parentRunID = "parent_run_id", agentID = "agent_id"
        case name, brief, depth, status, model
    }
}

/// How much of the context limit a conversation's saved turns take up in its next turn.
package struct ContextUsage: Sendable, Equatable, Decodable {
    package let bytes: Int
    package let limit: Int

    package init(bytes: Int, limit: Int) {
        self.bytes = bytes
        self.limit = limit
    }

    package var fraction: Double { limit > 0 ? min(1, max(0, Double(bytes) / Double(limit))) : 0 }
}

/// What a conversation read reports beside its turns. Nil fields are not reported.
package struct SavedOverview: Sendable, Equatable {
    /// [] verifies no delegations.
    package let subagents: [SavedSubagent]?
    package let context: ContextUsage?

    package init(subagents: [SavedSubagent]?, context: ContextUsage?) {
        self.subagents = subagents
        self.context = context
    }
}

extension Callosum {
    package func overview(of conversation: String) async throws -> SavedOverview {
        let saved = try await readConversation(conversation)
        guard saved.id == conversation else {
            throw CommandError.invalidRequest("The subagent roster came from a different conversation.")
        }
        return SavedOverview(subagents: saved.subagents, context: saved.context)
    }

    package func assistantChatOverview(id: String) async throws -> AssistantChatOverview {
        try Self.require(id, "assistant ID")
        let output = try await ProcessRunner.run(executable, arguments: ["assistant", "chat-show", id],
                                                 in: checkout, timeout: timeout)
        guard output.status == 0 else {
            throw CommandError.failed(status: output.status, stderr: String(output.stderrText.prefix(16 << 10)))
        }
        let saved = try ReadJSON.decode(ConversationView.self, from: output)
        if saved.id.isEmpty { return .unsaved }
        return .saved(SavedOverview(subagents: saved.subagents, context: saved.context))
    }
}

package enum AssistantChatOverview: Sendable, Equatable {
    case unsaved
    case saved(SavedOverview)
}
