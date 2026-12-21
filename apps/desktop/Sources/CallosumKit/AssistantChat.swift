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

    public func assistantChat(id: String, message: String, model: String = "") throws -> FollowUp {
        try Self.require(id, "assistant ID")
        try Self.require(message, "message")
        let model = model.trimmingCharacters(in: .whitespacesAndNewlines)
        let flags = model.isEmpty ? [] : ["--model", model]
        return try ProcessRunner.stream(executable, arguments: ["assistant", "chat"] + flags + [id, message],
                                        in: checkout) { FollowUpEvent($0) }
    }
}
