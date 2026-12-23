import Foundation

// The hosted-run transport: `callosum host bridge`, run in one checkout. Each
// operation is one bridge process that reads one JSON request from stdin and
// writes NDJSON envelopes to stdout, told apart by their keys; it exits 0 on
// success and 1 after an error envelope. The bridge finds the host of the
// checkout. Only a start may bring up a missing local runtime. Its stderr is not interpreted.
//
// The types below mirror `internal/hosted/wire`; unknown fields are ignored.

/// The host serving a checkout.
public struct HostInfo: Sendable, Equatable, Decodable {
    /// Random for each start of a host; a change means it restarted.
    public let instanceID: String
    public let pid: Int
    public let durable: Bool
    /// The canonical workspace of a durable host.
    public let workspace: String?

    private enum CodingKeys: String, CodingKey {
        case instanceID = "instance_id", pid, durable, workspace
    }
}

/// The lifecycle of a hosted run.
public enum HostedStatus: String, Sendable, Equatable, Decodable {
    case active
    /// Cancellation accepted, not yet settled.
    case stopping
    /// `result` is set.
    case ended
}

/// A private, payload-free notice about the local runtime and its work history.
public struct HostedDiagnostic: Sendable, Equatable, Decodable {
    public let kind: String
    public let message: String?
    public let runID: String?
    public let operationID: String?
    public let tool: String?
    public let reason: String?
    public let outcome: String?
    public let path: String?
    public let loaded: Bool?

    private enum CodingKeys: String, CodingKey {
        case kind, message, runID = "run_id", operationID = "operation_id", tool, reason, outcome, path, loaded
    }
}

/// A hosted run's state, complete up to `cursor`. It replaces everything a
/// client knew about the run up to that cursor, including the text.
public struct HostedSnapshot: Sendable, Equatable, Decodable {
    public let runID: String
    public let conversationID: String?
    public let workspace: String?
    public let ownerWorkspace: String?
    public let diagnostics: [HostedDiagnostic]
    /// Read from the work history: nothing will be replayed.
    public let saved: Bool
    /// Live in another process; this host cannot stream or cancel it.
    public let notOwned: Bool
    public let cursor: UInt64
    public let status: HostedStatus
    public let model: String?
    /// The latest progress state, such as "streaming" or "running_tool".
    public let state: String?
    /// All answer text observed so far.
    public let text: String
    public let result: HostedResult?

    private enum CodingKeys: String, CodingKey {
        case runID = "run_id", conversationID = "conversation_id", saved, notOwned = "not_owned"
        case cursor, status, model, state, text, result, workspace, ownerWorkspace = "owner_workspace", diagnostics
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        runID = try c.decode(String.self, forKey: .runID)
        conversationID = try c.decodeIfPresent(String.self, forKey: .conversationID).flatMap { $0.isEmpty ? nil : $0 }
        workspace = try c.decodeIfPresent(String.self, forKey: .workspace).flatMap { $0.isEmpty ? nil : $0 }
        ownerWorkspace = try c.decodeIfPresent(String.self, forKey: .ownerWorkspace).flatMap { $0.isEmpty ? nil : $0 }
        diagnostics = try c.decodeIfPresent([HostedDiagnostic].self, forKey: .diagnostics) ?? []
        saved = try c.decodeIfPresent(Bool.self, forKey: .saved) ?? false
        notOwned = try c.decodeIfPresent(Bool.self, forKey: .notOwned) ?? false
        cursor = try c.decode(UInt64.self, forKey: .cursor)
        status = try c.decode(HostedStatus.self, forKey: .status)
        model = try c.decodeIfPresent(String.self, forKey: .model)
        state = try c.decodeIfPresent(String.self, forKey: .state)
        text = try c.decodeIfPresent(String.self, forKey: .text) ?? ""
        result = try c.decodeIfPresent(HostedResult.self, forKey: .result)
    }
}

/// The terminal report of a hosted run.
public struct HostedResult: Sendable, Equatable, Decodable {
    public struct Usage: Sendable, Equatable, Decodable {
        public let input: Int
        public let output: Int
    }

    public struct Failure: Sendable, Equatable, Decodable {
        public let category: String
        /// Safe to show.
        public let message: String
    }

    /// "completed", "incomplete", "cancelled", "failed", or for a saved run
    /// "interrupted" or "stopped".
    public let outcome: String
    public let elapsedMS: Int64?
    public let commentaryEnds: [Int]?
    public let usage: Usage?
    public let toolCalls: Int?
    public let failure: Failure?

    private enum CodingKeys: String, CodingKey {
        case commentaryEnds = "commentary_ends"
        case outcome, elapsedMS = "elapsed_ms", usage, toolCalls = "tool_calls", failure
    }
}

/// One observation of a hosted run. Only the field for its `kind` is set.
public struct HostedEvent: Sendable, Equatable, Decodable {
    public struct Tool: Sendable, Equatable, Decodable {
        public let operationID: String
        public let name: String
        /// "started", "running" or "finished".
        public let phase: String
        public let outcome: String?
        public let changedPath: String?
        public let elapsedMS: Int64?
        public let shellStatus: String?
        public let exitCode: Int?

        private enum CodingKeys: String, CodingKey {
            case operationID = "operation_id", name, phase, outcome, changedPath = "changed_path"
            case elapsedMS = "elapsed_ms", shellStatus = "shell_status", exitCode = "exit_code"
        }
    }

    public struct Steering: Sendable, Equatable, Decodable {
        public let phase: String
        public let id: String?
    }

    /// "started", "state", "text", "request", "tool", "steering" or "outcome".
    public let kind: String
    public let state: String?
    public let text: String?
    public let tool: Tool?
    public let steering: Steering?
    public let result: HostedResult?
    public let diagnostic: HostedDiagnostic?
    public let request: Request?

    public struct Request: Sendable, Equatable, Decodable {
        public let number: Int
    }
}

/// One frame of an observation: exactly one of `event` and `snapshot`.
public struct HostedFrame: Sendable, Equatable, Decodable {
    /// The position to resume after.
    public let cursor: UInt64
    public let event: HostedEvent?
    public let snapshot: HostedSnapshot?

    /// Whether this frame reports the end of the run; nothing follows it.
    public var isEnd: Bool {
        event?.kind == "outcome" || snapshot?.status == .ended
    }
}

/// A start the host accepted, or a resend it recognized.
public struct HostedStart: Sendable, Equatable {
    public let run: HostedSnapshot
    /// The request ID named a run that already existed; nothing new started.
    public let duplicate: Bool
}

/// A stable refusal code of the host or bridge.
public struct HostErrorCode: RawRepresentable, Hashable, Sendable {
    public let rawValue: String
    public init(rawValue: String) { self.rawValue = rawValue }

    /// No host serves the checkout. Nothing was sent.
    public static let unavailable = Self(rawValue: "unavailable")
    public static let invalidRequest = Self(rawValue: "invalid_request")
    public static let unknownRun = Self(rawValue: "unknown_run")
    public static let requestConflict = Self(rawValue: "request_conflict")
    public static let notOwner = Self(rawValue: "not_owner")
    public static let workspaceMismatch = Self(rawValue: "workspace_mismatch")
    public static let busy = Self(rawValue: "busy")
    /// The conversation has an active run: steer it instead.
    public static let conversationBusy = Self(rawValue: "conversation_busy")
    /// The run takes no steering: it ended or is finishing.
    public static let notSteerable = Self(rawValue: "not_steerable")
    /// A start, steer or cancel may have reached the host; resend it with
    /// the same request ID.
    public static let uncertain = Self(rawValue: "uncertain")
    /// The host stopped answering; observe again after the last cursor.
    public static let disconnected = Self(rawValue: "disconnected")
    public static let shuttingDown = Self(rawValue: "shutting_down")
    public static let `internal` = Self(rawValue: "internal")
}

/// Why a bridge operation gave no result.
public enum HostBridgeError: Error, Sendable, Equatable, LocalizedError {
    /// The bridge or host refused the request with a stable code.
    case refused(code: HostErrorCode, message: String)
    /// The bridge could not be started.
    case launchFailed(String)
    /// The bridge did not answer in time and was stopped.
    case timedOut
    /// The bridge exited without a result; `stderr` is bounded and shown
    /// verbatim, never interpreted.
    case exited(status: Int32, stderr: String)
    /// The bridge wrote something that is not the contract.
    case protocolViolation(String)
    /// An observation ended before the run did.
    case disconnected

    public var errorDescription: String? {
        switch self {
        case .refused(let code, let message): message.isEmpty ? code.rawValue : message
        case .launchFailed(let reason): reason
        case .timedOut: "The host bridge did not answer in time."
        case .exited(let status, let stderr):
            stderr.isEmpty ? "The host bridge exited with status \(status) without a result."
                : "The host bridge exited with status \(status) without a result: \(stderr)"
        case .protocolViolation(let reason): "The host bridge's reply is not in the expected format (\(reason)). Use matching versions of callosum and the app."
        case .disconnected: "The connection to the run ended before the run did."
        }
    }

    /// Whether a start that failed this way may have reached the host. Such a
    /// start must not be resent automatically; resending it with the same
    /// request ID is safe, because the host deduplicates it.
    public var mayHaveStarted: Bool {
        switch self {
        case .refused(let code, _): code == .uncertain || code == .internal
        case .launchFailed: false
        case .timedOut, .exited, .protocolViolation, .disconnected: true
        }
    }
}

/// An event of an observation; the stream finishes after an end frame or a
/// failure.
public enum HostObserveEvent: Sendable, Equatable {
    case frame(HostedFrame)
    case failed(HostBridgeError)
}

/// A running observation. Detaching or dropping it never cancels the run.
public final class HostObservation: Sendable {
    public let events: AsyncStream<HostObserveEvent>
    private let process: RunningProcess<ProcessEvent>

    init(events: AsyncStream<HostObserveEvent>, process: RunningProcess<ProcessEvent>) {
        self.events = events
        self.process = process
    }

    /// Stops following; the run continues in the host.
    public func detach() { process.terminate() }
}

/// `callosum host bridge` in one checkout.
public struct HostBridge: Sendable {
    public static let version = 1
    public var executable: URL
    /// The working directory: the bridge serves this checkout's host.
    public var checkout: URL
    /// The limit for every operation but `observe`.
    public var timeout: Duration

    public init(executable: URL, checkout: URL, timeout: Duration = .seconds(30)) {
        self.executable = executable
        self.checkout = checkout
        self.timeout = timeout
    }

    /// A new random request ID for a start or steering message.
    public static func newRequestID() -> String { "desktop-" + UUID().uuidString.lowercased() }

    public func status() async throws -> HostInfo {
        try await call(Request(op: "status"), type: "status", as: StatusReply.self).host
    }

    func models() async throws -> ModelCatalog.Response {
        try await call(Request(op: "models"), type: "models", as: ModelsReply.self).catalog
    }

    func usage() async throws -> ProviderUsage.Response {
        try await call(Request(op: "usage"), type: "usage", as: UsageReply.self).usage
    }

    /// The host's active runs.
    public func activeRuns() async throws -> [HostedSnapshot] {
        try await call(Request(op: "list"), type: "runs", as: RunsReply.self).runs
    }

    /// Starts a run, in `conversationID` when set, else in a new conversation.
    /// Never resent automatically: on a failure that `mayHaveStarted`, resend
    /// with the same `requestID` only when the user asks.
    public func start(requestID: String, prompt: String, conversationID: String? = nil,
                      modelChoice: TurnModelChoice = .init(), skill: String? = nil, attachments: [URL] = [],
                      options: ConversationStartOptions = .init()) async throws -> HostedStart {
        try Self.require(requestID, "request ID")
        try Self.require(prompt, "message")
        if let conversationID { try Self.require(conversationID, "conversation ID") }
        var request = Request(op: "start")
        request.requestID = requestID
        request.prompt = prompt
        request.skill = skill
        request.attachments = attachments.isEmpty ? nil : attachments.map(\.path)
        request.conversationID = conversationID
        let choice = modelChoice.trimmed
        request.upstream = choice.upstream.isEmpty ? nil : choice.upstream
        request.model = choice.model.isEmpty ? nil : choice.model
        request.effort = choice.effort?.rawValue
        func field(_ value: String) -> String? {
            let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
            return trimmed.isEmpty ? nil : trimmed
        }
        request.name = field(options.name)
        request.machine = field(options.machine)
        if options.worktree {
            request.worktree = true
            request.revision = field(options.revision)
            request.branch = field(options.branch)
        }
        let reply = try await call(request, type: "started", as: StartReply.self)
        return HostedStart(run: reply.run, duplicate: reply.duplicate ?? false)
    }

    /// Asks the host to cancel a run; idempotent.
    public func cancel(_ runID: String) async throws -> HostedSnapshot {
        try Self.require(runID, "run ID")
        var request = Request(op: "cancel")
        request.runID = runID
        return try await call(request, type: "cancelled", as: RunReply.self).run
    }

    /// Sends a steering message to an active run and returns its steering ID.
    public func steer(_ runID: String, requestID: String, message: String) async throws -> String {
        try Self.require(runID, "run ID")
        try Self.require(requestID, "request ID")
        try Self.require(message, "steering message")
        var request = Request(op: "steer")
        request.runID = runID
        request.requestID = requestID
        request.message = message
        return try await call(request, type: "steered", as: SteerReply.self).steeringID
    }

    /// Follows a run: from a snapshot, or after `after` when the host still
    /// retains it.
    public func observe(_ runID: String, after: UInt64? = nil) throws -> HostObservation {
        try Self.require(runID, "run ID")
        var request = Request(op: "observe")
        request.runID = runID
        request.after = after
        let process: RunningProcess<ProcessEvent>
        do {
            process = try ProcessRunner.stream(executable, arguments: Self.arguments, in: checkout,
                                               input: try Self.encode(request), stdoutLines: true) { $0 }
        } catch let error as CommandError {
            throw HostBridgeError.launchFailed(error.localizedDescription)
        }
        let (events, continuation) = AsyncStream<HostObserveEvent>.makeStream()
        let pump = Task {
            var outcome: HostBridgeError? = .disconnected
            var stderr = ""
            loop: for await event in process.events {
                switch event {
                case .stdout(let line):
                    guard outcome == .disconnected else { continue }
                    if line.allSatisfy(\.isWhitespace) { continue }
                    do {
                        let frame = try Self.decode(Data(line.utf8), type: "frame", as: FrameReply.self).frame
                        continuation.yield(.frame(frame))
                        if frame.isEnd { outcome = nil }
                    } catch let error as HostBridgeError {
                        outcome = error
                        if case .protocolViolation = error { process.terminate() }
                    } catch {
                        outcome = .protocolViolation("undecodable frame")
                        process.terminate()
                    }
                case .stderr(let line):
                    if stderr.count < 4096 { stderr += (stderr.isEmpty ? "" : "\n") + line }
                case .exit(let status):
                    if outcome == .disconnected, status != 0, status < 128 {
                        outcome = .exited(status: status, stderr: stderr)
                    }
                    break loop
                }
            }
            if Task.isCancelled { outcome = nil }
            if let outcome { continuation.yield(.failed(outcome)) }
            continuation.finish()
        }
        continuation.onTermination = { _ in pump.cancel() }
        return HostObservation(events: events, process: process)
    }

    // MARK: Transport

    static let arguments = ["host", "bridge"]

    struct Request: Encodable {
        let version = HostBridge.version
        let op: String
        var requestID: String?
        var prompt: String?
        var conversationID: String?
        var runID: String?
        var after: UInt64?
        var message: String?
        var upstream: String?
        var model: String?
        var effort: String?
        var skill: String?
        var attachments: [String]?

        var name: String?
        var worktree: Bool?
        var revision: String?
        var branch: String?
        var machine: String?

        init(op: String) { self.op = op }

        private enum CodingKeys: String, CodingKey {
            case version, op, requestID = "request_id", prompt, conversationID = "conversation_id"
            case runID = "run_id", after, message, upstream, model, effort, skill, attachments
            case name, worktree, revision, branch, machine
        }
    }

    private struct Header: Decodable {
        let version: Int?
        let type: String?
        let error: ErrorBody?
    }

    private struct ErrorBody: Decodable {
        let code: String
        let message: String?
    }

    private struct StatusReply: Decodable { let host: HostInfo }
    private struct ModelsReply: Decodable { let catalog: ModelCatalog.Response }
    private struct UsageReply: Decodable { let usage: ProviderUsage.Response }
    private struct RunsReply: Decodable { let runs: [HostedSnapshot] }
    private struct StartReply: Decodable {
        let run: HostedSnapshot
        let duplicate: Bool?
    }
    private struct RunReply: Decodable { let run: HostedSnapshot }
    private struct SteerReply: Decodable {
        let steeringID: String
        private enum CodingKeys: String, CodingKey { case steeringID = "steering_id" }
    }
    private struct FrameReply: Decodable { let frame: HostedFrame }

    private func call<Reply: Decodable>(_ request: Request, type: String, as reply: Reply.Type) async throws -> Reply {
        let output: ProcessOutput
        do {
            output = try await ProcessRunner.run(executable, arguments: Self.arguments, in: checkout,
                                                 input: try Self.encode(request),
                                                 environment: request.op == "start" ? ["CALLOSUM_DESKTOP_RUNTIME": "1"] : [:],
                                                 timeout: timeout, limit: 16 << 20)
        } catch let error as CommandError {
            switch error {
            case .timedOut: throw HostBridgeError.timedOut
            default: throw HostBridgeError.launchFailed(error.localizedDescription)
            }
        }
        let lines = output.stdout.split(separator: UInt8(ascii: "\n"))
            .filter { !$0.allSatisfy { $0 == UInt8(ascii: " ") || $0 == UInt8(ascii: "\r") } }
        guard !output.stdoutTruncated else { throw HostBridgeError.protocolViolation("reply too large") }
        guard let line = lines.first else {
            throw HostBridgeError.exited(status: output.status,
                                         stderr: String(output.stderrText.prefix(4096)).trimmingCharacters(in: .whitespacesAndNewlines))
        }
        guard lines.count == 1 else { throw HostBridgeError.protocolViolation("more than one reply") }
        let value = try Self.decode(Data(line), type: type, as: reply)
        guard output.status == 0 else {
            throw HostBridgeError.protocolViolation("a result with exit status \(output.status)")
        }
        return value
    }

    /// Decodes one envelope: a refusal throws `.refused`.
    private static func decode<Reply: Decodable>(_ line: Data, type: String, as reply: Reply.Type) throws -> Reply {
        let decoder = JSONDecoder()
        guard let header = try? decoder.decode(Header.self, from: line) else {
            throw HostBridgeError.protocolViolation("not JSON")
        }
        guard header.version == version else {
            throw HostBridgeError.protocolViolation("version \(header.version.map(String.init) ?? "missing"), expected \(version)")
        }
        if let error = header.error {
            throw HostBridgeError.refused(code: HostErrorCode(rawValue: error.code), message: error.message ?? "")
        }
        // The bridge names no type; a type, if a later one sends it, must match.
        if let actual = header.type, actual != type {
            throw HostBridgeError.protocolViolation("type \(actual), expected \(type)")
        }
        do {
            return try decoder.decode(reply, from: line)
        } catch {
            throw HostBridgeError.protocolViolation("malformed \(type)")
        }
    }

    private static func encode(_ request: Request) throws -> Data {
        var data = try JSONEncoder().encode(request)
        data.append(UInt8(ascii: "\n"))
        return data
    }

    private static func require(_ value: String, _ name: String) throws {
        if value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            throw CommandError.invalidRequest("The \(name) is empty.")
        }
    }
}
