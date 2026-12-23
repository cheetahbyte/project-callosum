import Foundation

/// The dedicated chat for a project-agent membership, even before its first turn.
public struct ProjectAgentChatEntry: Sendable, Equatable, Decodable, Identifiable {
    public struct ID: Sendable, Hashable {
        public let project: String
        public let agent: String
    }

    public let projectID: String
    public let projectName: String
    public let agentID: String
    public let name: String
    public let workspace: String
    public let conversationID: String?

    public var id: ID { ID(project: projectID, agent: agentID) }

    private enum CodingKeys: String, CodingKey {
        case projectID = "project_id", projectName = "project_name", agentID = "id"
        case name, workspace, conversationID = "conversation_id"
    }
}

extension Callosum {
    /// Global discovery. The command does not use this client's checkout as a filter.
    public func projectAgentChats() async throws -> [ProjectAgentChatEntry] {
        try await read(["project-agent-chats"], as: ProjectAgentChatsView.self).agents
    }

    public func projectChat(id: String, agent: String, message: String, modelChoice: TurnModelChoice = .init(), skill: String? = nil, attachments: [URL] = []) throws -> FollowUp {
        try projectAgentRun("chat", id: id, agent: agent, text: message, modelChoice: modelChoice, skill: skill, attachments: attachments)
    }

    public func assignProjectWork(id: String, agent: String, instructions: String, modelChoice: TurnModelChoice = .init()) throws -> FollowUp {
        try projectAgentRun("assign", id: id, agent: agent, text: instructions, modelChoice: modelChoice)
    }

    public func takeOverProjectConversation(agent: String, conversation: String) async throws {
        try Self.require(agent, "project agent")
        // The CLI can resolve prefixes; this control must only take over the exact target.
        guard try await readConversation(conversation).id == conversation else {
            throw CommandError.invalidRequest("Enter the full conversation ID, not a prefix.")
        }
        let output = try await ProcessRunner.run(executable, arguments: ["project", "takeover", agent, conversation],
                                                 in: checkout, timeout: timeout)
        guard output.status == 0 else {
            throw CommandError.failed(status: output.status, stderr: String(output.stderrText.prefix(16 << 10)))
        }
    }

    private func projectAgentRun(_ action: String, id: String, agent: String, text: String, modelChoice: TurnModelChoice, skill: String? = nil, attachments: [URL] = []) throws -> FollowUp {
        try Self.require(id, "request ID")
        try Self.require(agent, "project agent")
        try Self.require(text, action == "chat" ? "message" : "instructions")
        return try ProcessRunner.stream(executable, arguments: ["project", action, "--id", id] + modelChoice.arguments + Self.skillArguments(skill) + Self.attachArguments(attachments) + [agent, text],
                                        in: checkout, environment: action == "chat" ? UserQuestion.interactiveEnvironment : RunActivity.environment) { FollowUpEvent($0) }
    }
}

private struct ProjectAgentChatsView: Decodable {
    let agents: [ProjectAgentChatEntry]
}
