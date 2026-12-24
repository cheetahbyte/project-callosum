import Foundation

extension Callosum {
    /// A standalone transcript, keyed by assistant ID rather than checkout.
    public func assistantChatTurns(id: String) async throws -> [Turn] {
        try Self.require(id, "assistant ID")
        let output = try await ProcessRunner.run(executable, arguments: ["assistant", "chat-show", id],
                                                 in: checkout, timeout: timeout)
        guard output.status == 0 else {
            throw CommandError.failed(status: output.status, stderr: String(output.stderrText.prefix(16 << 10)))
        }
        return try ReadJSON.decode(ConversationView.self, from: output).turns
    }

    public func assistantChat(id: String, message: String, choice: TurnModelChoice = .init(), skill: String? = nil, attachments: [URL] = []) throws -> FollowUp {
        try Self.require(id, "assistant ID")
        try Self.require(message, "message")
        return try ProcessRunner.stream(executable, arguments: ["assistant", "chat"] + choice.arguments + Self.skillArguments(skill) + Self.attachArguments(attachments) + [id, message],
                                        in: checkout, environment: UserQuestion.interactiveEnvironment) { FollowUpEvent($0) }
    }
}
