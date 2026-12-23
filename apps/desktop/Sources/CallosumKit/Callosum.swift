import Foundation

/// The local `callosum` command, run in one checkout.
public struct Callosum: Sendable {
    public var executable: URL
    /// The working directory of every command.
    public var checkout: URL
    /// The limit for read-only commands. A follow-up has none.
    public var timeout: Duration

    public init(executable: URL, checkout: URL, timeout: Duration = .seconds(30)) {
        self.executable = executable
        self.checkout = checkout
        self.timeout = timeout
    }

    public func conversations() async throws -> [ConversationSummary] {
        try await read(["conversations"], as: ConversationsView.self).conversations
    }

    public func turns(of conversation: String) async throws -> [Turn] {
        try await readConversation(conversation).turns
    }

    /// Assistant work links are exact IDs, not user-entered prefixes.
    package func assistantResultTurns(conversation: String, run: String) async throws -> [Turn] {
        let saved = try await readConversation(conversation)
        guard saved.id == conversation, saved.turns.contains(where: { $0.runID == run }) else {
            throw ReadError.assistantResultMismatch
        }
        return saved.turns
    }

    func readConversation(_ id: String) async throws -> ConversationView {
        try Self.require(id, "conversation ID")
        return try await read(["conversation", id], as: ConversationView.self)
    }

    public func run(_ id: String) async throws -> RunRecord {
        try Self.require(id, "run ID")
        return try await read(["run", id], as: RunView.self).run
    }

    public func runsChanging(_ path: String) async throws -> [PathChange] {
        try Self.require(path, "path")
        return try await read(["changes", path], as: ChangesView.self).changes
    }

    /// Starts `callosum resume ID "text"` as an agent run. Text beginning
    /// with `-` stays a positional argument. Call `stop()` to interrupt it.
    /// - Throws: `CommandError.invalidRequest` for blank text or ID, before
    ///   launching anything, or `.launchFailed`.
    public func followUp(_ conversation: String, text: String, modelChoice: TurnModelChoice = .init(), skill: String? = nil, attachments: [URL] = []) throws -> FollowUp {
        try Self.require(conversation, "conversation ID")
        try Self.require(text, "follow-up")
        return try ProcessRunner.stream(executable, arguments: modelChoice.arguments + Self.skillArguments(skill) + Self.attachArguments(attachments) + ["resume", conversation, text], in: checkout, environment: RunActivity.environment) { FollowUpEvent($0) }
    }

    /// Starts `callosum -- "text"`: an agent run in a new saved conversation.
    /// `--` makes the text the prompt even if it names a subcommand or begins
    /// with `-`. Events are those of a follow-up; the `accepted` progress line
    /// names the new conversation. Call `stop()` to interrupt it.
    /// - Throws: `CommandError.invalidRequest` for blank text, before
    ///   launching anything, or `.launchFailed`.
    public func start(text: String, modelChoice: TurnModelChoice = .init(), skill: String? = nil, attachments: [URL] = [],
                      options: ConversationStartOptions = .init()) throws -> FollowUp {
        try Self.require(text, "message")
        guard options.isValid else { throw CommandError.invalidRequest("Enter a computer and workspace as COMPUTER/WORKSPACE.") }
        return try ProcessRunner.stream(executable, arguments: modelChoice.arguments + Self.skillArguments(skill) + Self.attachArguments(attachments) + options.arguments + ["--", text], in: checkout, environment: RunActivity.environment) { FollowUpEvent($0) }
    }

    /// Delivers steering to a live run in this exact checkout, without starting a turn.
    public func steer(_ run: String, text: String) async throws {
        try Self.require(run, "run ID")
        try Self.require(text, "steering message")
        let output = try await ProcessRunner.run(executable, arguments: ["steer", run, text],
                                                 in: checkout, timeout: timeout, limit: 16 << 10)
        guard output.status == 0 else {
            throw CommandError.failed(status: output.status, stderr: output.stderrText)
        }
    }

    static func attachArguments(_ files: [URL]) -> [String] {
        files.flatMap { ["--attach", $0.path] }
    }

    static func skillArguments(_ name: String?) -> [String] {
        name.map { ["--skill", $0] } ?? []
    }

    func read<View: Decodable>(_ arguments: [String], as type: View.Type) async throws -> View {
        try ReadJSON.decode(type, from: await readOutput(arguments))
    }

    func readOutput(_ arguments: [String], limit: Int = 8 << 20) async throws -> ProcessOutput {
        let output = try await ProcessRunner.run(executable, arguments: ["read"] + arguments, in: checkout, timeout: timeout, limit: limit)
        guard output.status == 0 else {
            throw CommandError.failed(status: output.status, stderr: String(output.stderrText.prefix(16 << 10)))
        }
        return output
    }

    /// The command refuses blank arguments; refuse them before launching.
    static func require(_ value: String, _ name: String) throws {
        if value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            throw CommandError.invalidRequest("The \(name) is empty.")
        }
    }
}
