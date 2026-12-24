import Foundation

/// Connects one runtime to Soma. The runtime signs in and keeps the token;
/// no answer contains it.
public protocol SomaCommand: Sendable {
    /// The Soma configuration and the progress of a sign-in.
    func soma() async throws -> SomaStatus
    /// Begins a sign-in, at the server in use unless another is named, and
    /// returns once there is a code to show.
    func connectSoma(endpoint: String?) async throws -> SomaStatus
    func cancelSomaSignIn(id: String) async throws -> SomaStatus
    /// Sets the runtime's default model. An empty choice follows the default of
    /// the Soma account.
    func chooseSomaModel(_ choice: TurnModelChoice) async throws -> SomaStatus
    /// Forgets the connection and revokes its token, and no other.
    func disconnectSoma() async throws -> SomaStatus
    /// The models the runtime's Soma account offers.
    func models() async throws -> ModelCatalog
}

extension SomaCommand {
    static func useArguments(_ choice: TurnModelChoice) throws -> [String] {
        let choice = choice.trimmed
        if choice == .init() { return ["use", "--account-default"] }
        try Callosum.require(choice.upstream, "upstream")
        try Callosum.require(choice.model, "model")
        return ["use"] + (choice.effort.map { ["--effort", $0.rawValue] } ?? []) + [choice.upstream, choice.model]
    }
}

/// The Soma account of this Mac's own runtime, through `callosum soma`. It
/// needs no host or checkout. A sign-in lasts as long as its command, which
/// this object owns.
@MainActor public final class LocalSoma: SomaCommand {
    public nonisolated let executable: URL
    private nonisolated let timeout: Duration
    private var signIn: SignIn?
    /// The latest sign-in that ended, as a host would report it.
    private var ended: SomaStatus.SignIn?

    /// Settings files of a checkout must not decide this Mac's account.
    private nonisolated static let directory = FileManager.default.homeDirectoryForCurrentUser

    @MainActor private final class SignIn {
        let process: RunningProcess<ProcessEvent>
        var latest: SomaStatus?
        var diagnostics: [String] = []
        var exit: Int32?
        var waiting: [CheckedContinuation<Void, Never>] = []

        init(_ process: RunningProcess<ProcessEvent>) { self.process = process }

        func follow() async {
            for await event in process.events {
                switch event {
                case .stdout(let line):
                    let output = ProcessOutput(status: 0, stdout: Data(line.utf8), stderr: Data(), stdoutTruncated: false, stderrTruncated: false)
                    if let status = try? ReadJSON.decode(SomaStatus.self, from: output) { latest = status }
                case .stderr(let line): if diagnostics.count < 20 { diagnostics.append(line) }
                case .exit(let status): exit = status
                }
                if latest != nil || exit != nil { resume() }
            }
            exit = exit ?? 1
            resume()
        }

        /// Waits for the code, or for the end.
        func answer() async { while latest == nil, exit == nil { await change() } }
        func end() async { while exit == nil { await change() } }

        private func change() async { await withCheckedContinuation { waiting.append($0) } }
        private func resume() {
            let ready = waiting
            waiting = []
            for continuation in ready { continuation.resume() }
        }
    }

    public nonisolated init(executable: URL, timeout: Duration = .seconds(45)) {
        self.executable = executable
        self.timeout = timeout
    }

    public func soma() async throws -> SomaStatus {
        if let signIn, signIn.exit == nil, let latest = signIn.latest { return latest }
        return try await perform(["status"])
    }

    public func connectSoma(endpoint: String?) async throws -> SomaStatus {
        await stopSignIn()
        ended = nil
        let process = try ProcessRunner.stream(executable, arguments: ["soma", "--json", "connect"] + (endpoint.map { [$0] } ?? []),
                                               in: Self.directory, stdoutLines: true) { $0 }
        let signIn = SignIn(process)
        self.signIn = signIn
        Task {
            await signIn.follow()
            if self.signIn === signIn { self.ended = signIn.latest?.signIn.flatMap { $0.isOpen ? nil : $0 } }
        }
        await signIn.answer()
        guard let status = signIn.latest else {
            throw CommandError.failed(status: signIn.exit ?? 1, stderr: signIn.diagnostics.joined(separator: "\n"))
        }
        return status
    }

    public func cancelSomaSignIn(id: String) async throws -> SomaStatus {
        if signIn?.latest?.signIn?.id == id { await stopSignIn() }
        return try await soma()
    }

    public func chooseSomaModel(_ choice: TurnModelChoice) async throws -> SomaStatus { try await perform(Self.useArguments(choice)) }

    public func disconnectSoma() async throws -> SomaStatus {
        await stopSignIn()
        return try await perform(["disconnect"])
    }

    public func models() async throws -> ModelCatalog {
        try await ModelCatalog.load(executable: executable, checkout: Self.directory, hosted: false)
    }

    /// Cancels an open sign-in without waiting for it, as when the app quits.
    public func stop() {
        if signIn?.exit == nil { signIn?.process.interrupt() }
    }

    private func stopSignIn() async {
        guard let signIn else { return }
        stop()
        await signIn.end()
        ended = signIn.latest?.signIn.flatMap { $0.isOpen ? nil : $0 }
    }

    private func perform(_ arguments: [String]) async throws -> SomaStatus {
        let output = try await ProcessRunner.run(executable, arguments: ["soma", "--json"] + arguments, in: Self.directory, timeout: timeout)
        guard output.status == 0 else {
            throw CommandError.failed(status: output.status, stderr: String(output.stderrText.prefix(16 << 10)))
        }
        var status = try ReadJSON.decode(SomaStatus.self, from: output)
        status.signIn = ended
        return status
    }
}
