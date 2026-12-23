import Foundation

/// The credential one personal host issued to this Mac. `data` is secret and
/// is passed back to the command unchanged.
public struct HostEnrollment: Sendable, Equatable {
    public let data: Data
    /// The host's HOST:PORT. It identifies the host in the app.
    public let address: String
    public let somaKey: String?

    public init(data: Data) throws {
        struct Destination: Decodable {
            let address: String
            let soma_key: String?
        }
        // The decoding error could quote the credential, so it is not passed on.
        guard let destination = try? JSONDecoder().decode(Destination.self, from: data), !destination.address.isEmpty else {
            throw CommandError.invalidRequest("The host’s credential has no address. Check that the host and this app are from the same version.")
        }
        self.data = data
        self.address = destination.address
        self.somaKey = destination.soma_key
    }
}

/// The assistants of one personal host, through `callosum host assistant`.
/// The credential travels on stdin only. Nothing here falls back to local work.
public struct PersonalHostCommand: SomaCommand, Hashable {
    public let executable: URL
    public let credential: Data
    /// The limit for everything but a chat turn.
    public var timeout: Duration

    /// No operation depends on a checkout.
    private static let directory = FileManager.default.homeDirectoryForCurrentUser

    public init(executable: URL, credential: Data, timeout: Duration = .seconds(30)) {
        self.executable = executable
        self.credential = credential
        self.timeout = timeout
    }

    /// Uses up a single-use invitation. After an error, the host may still have
    /// enrolled this Mac.
    public static func redeem(_ invitation: String, executable: URL, timeout: Duration = .seconds(60)) async throws -> HostEnrollment {
        try Callosum.require(invitation, "invitation")
        let input = Data(invitation.trimmingCharacters(in: .whitespacesAndNewlines).utf8)
        return try HostEnrollment(data: await output(executable, ["device", "redeem"], input: input, timeout: timeout).stdout)
    }

    public func assistants() async throws -> [Assistant] {
        try ReadJSON.decode(AssistantsView.self, from: await perform(["list"])).assistants
    }

    public func turns(assistantID: String) async throws -> [Turn] {
        try Callosum.require(assistantID, "assistant ID")
        return try ReadJSON.decode(ConversationView.self, from: await perform(["chat-show", assistantID])).turns
    }

    /// The skills the host's assistants can use in their main chats.
    public func skills() async throws -> [SkillSummary] {
        try ReadJSON.decode(SkillsView.self, from: await perform(["skills"])).skills
    }

    /// The saved transcript of project work the assistant started, by the run of that work.
    public func projectTurns(assistantID: String, runID: String) async throws -> [Turn] {
        try Callosum.require(assistantID, "assistant ID")
        try Callosum.require(runID, "run ID")
        return try ReadJSON.decode(ConversationView.self, from: await perform(["project-turns", assistantID, runID])).turns
    }

    /// The host's Soma configuration and the progress of a sign-in.
    public func soma() async throws -> SomaStatus { try await soma(["status"]) }

    /// Begins connecting the host to Soma, at the server it uses unless another
    /// is named. The host waits for the approval, also without this app.
    public func connectSoma(endpoint: String?) async throws -> SomaStatus {
        try await soma(["connect"] + (endpoint.map { [$0] } ?? []))
    }

    public func enrollSoma(thumbprint: String, expiresAt: Int64 = 0) async throws -> SomaEnrollment {
        try ReadJSON.decode(SomaEnrollment.self, from: await perform(
            ["enroll", thumbprint] + (expiresAt == 0 ? [] : [String(expiresAt)]), of: "soma"), versioned: false)
    }

    public func cancelSomaSignIn(id: String) async throws -> SomaStatus {
        try Callosum.require(id, "sign-in ID")
        return try await soma(["cancel", id])
    }

    public func chooseSomaModel(_ choice: TurnModelChoice) async throws -> SomaStatus {
        try await soma(Self.useArguments(choice))
    }

    public func disconnectSoma() async throws -> SomaStatus { try await soma(["disconnect"]) }

    /// The models the host's own Soma account offers.
    public func models() async throws -> ModelCatalog {
        try ModelCatalog(ReadJSON.decode(ModelCatalog.Response.self, from: await perform(["models"], of: "soma")))
    }

    private func soma(_ arguments: [String]) async throws -> SomaStatus {
        try ReadJSON.decode(SomaStatus.self, from: await perform(arguments, of: "soma"))
    }

    /// Stops the assistant's active turn on the host.
    public func stop(assistantID: String) async throws {
        try Callosum.require(assistantID, "assistant ID")
        _ = try await perform(["stop", assistantID])
    }

    /// Sends a message with files of this Mac and follows the reply. The model
    /// and skill are the host's. The host runs a request ID at most once. Ending the returned process only stops following; use
    /// `stop(assistantID:)` to stop the turn.
    public func chat(assistantID: String, message: String, requestID: String, choice: TurnModelChoice = .init(),
                     skill: String? = nil, attachments: [URL] = []) throws -> FollowUp {
        try Callosum.require(assistantID, "assistant ID")
        try Callosum.require(message, "message")
        return try ProcessRunner.stream(executable, arguments: Self.arguments(of: "assistant") + ["chat", "--request-id", requestID] + choice.arguments
                                            + Callosum.skillArguments(skill) + Callosum.attachArguments(attachments) + [assistantID, message],
                                        in: Self.directory, input: credential) { FollowUpEvent($0) }
    }

    /// The largest file a message takes.
    private static let largestFile = 20 << 20

    /// The bytes of a file sent with a turn of the assistant's chat, by its
    /// position in `Turn.attachments`.
    public func attachment(assistantID: String, runID: String, index: Int) async throws -> Data {
        try Callosum.require(assistantID, "assistant ID")
        try Callosum.require(runID, "run ID")
        // A file takes longer than a listing on a slow connection.
        let output = try await Self.output(executable, Self.arguments(of: "assistant") + ["attachment", assistantID, runID, String(index)],
                                           input: credential, timeout: max(timeout, .seconds(300)), limit: Self.largestFile)
        guard !output.stdoutTruncated else { throw CommandError.invalidRequest("The host sent more than the largest file a message takes.") }
        return output.stdout
    }

    private static func arguments(of command: String) -> [String] { ["host", command, "--credential-file", "-"] }

    func perform(_ arguments: [String], of command: String = "assistant", limit: Int = 8 << 20) async throws -> ProcessOutput {
        try await Self.output(executable, Self.arguments(of: command) + arguments, input: credential, timeout: timeout, limit: limit)
    }

    private static func output(_ executable: URL, _ arguments: [String], input: Data, timeout: Duration,
                               limit: Int = 8 << 20) async throws -> ProcessOutput {
        let output = try await ProcessRunner.run(executable, arguments: arguments, in: directory, input: input, timeout: timeout, limit: limit)
        guard output.status == 0 else {
            throw CommandError.failed(status: output.status, stderr: String(output.stderrText.prefix(16 << 10)))
        }
        return output
    }
}
