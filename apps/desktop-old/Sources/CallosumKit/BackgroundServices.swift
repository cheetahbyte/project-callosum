import Darwin
import Foundation

/// What the operating system reports about a service. A running process says
/// nothing about its connections.
public struct ServiceStatus: Sendable, Equatable, Decodable {
    public let installed: Bool
    public let running: Bool
    public let label: String

    public init(installed: Bool, running: Bool, label: String) {
        self.installed = installed
        self.running = running
        self.label = label
    }
}

public enum ServiceAction: String, Sendable, CaseIterable {
    case install, status, stop, start, restart, uninstall
}

public enum BackgroundError: Error, Sendable, Equatable, LocalizedError {
    case unreadable
    /// The named command predates background services.
    case unsupported(String)

    public var errorDescription: String? {
        switch self {
        case .unreadable: "The command did not return a valid answer. Use matching versions of Callosum and its commands."
        case .unsupported(let name): "This version of \(name) can’t manage background services. Update it to match the app."
        }
    }
}

/// An IP address and port that a Computer can dial. It names one interface,
/// so that no address is exposed that the user did not enter.
public struct ListenAddress: Sendable, Equatable {
    public let text: String

    public init?(_ text: String) {
        let text = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let colon = text.lastIndex(of: ":") else { return nil }
        let digits = text[text.index(after: colon)...]
        guard digits.allSatisfy({ $0.isASCII && $0.isNumber }), let port = UInt16(digits), port != 0 else { return nil }
        let host = String(text[..<colon])
        let isSpecific: Bool
        if host.hasPrefix("["), host.hasSuffix("]") {
            var address = in6_addr()
            isSpecific = inet_pton(AF_INET6, String(host.dropFirst().dropLast()), &address) == 1
                && withUnsafeBytes(of: address) { $0.contains { $0 != 0 } }
        } else {
            var address = in_addr()
            isSpecific = inet_pton(AF_INET, host, &address) == 1 && address.s_addr != 0
        }
        guard isSpecific else { return nil }
        self.text = text
    }
}

/// Single-use invitations from Computer hubs, to share this Mac with them. Its
/// descriptions leave the tokens out, so that they cannot reach a log by accident.
public struct HubInvitations: Sendable, CustomStringConvertible, CustomDebugStringConvertible, CustomReflectable {
    private static let prefix = "callosum-pair-"
    private let tokens: [String]

    /// Reads invitations separated by whitespace, which none contains. Returns
    /// nil unless every one is from a Computer hub.
    public init?(_ text: String) {
        tokens = text.split(whereSeparator: \.isWhitespace).map(String.init)
        guard !tokens.isEmpty, tokens.allSatisfy({ $0.hasPrefix(Self.prefix) && $0 != Self.prefix }) else { return nil }
    }

    fileprivate var input: Data { Data(tokens.map { $0 + "\n" }.joined().utf8) }

    /// Setup promises not to quote an invitation. This holds even if it does.
    fileprivate static func redact(_ text: String) -> String {
        text.replacing(/callosum-pair-[A-Za-z0-9._\-]+/, with: "[invitation]")
    }

    public var description: String { "HubInvitations" }
    public var debugDescription: String { description }
    public var customMirror: Mirror { Mirror(self, children: []) }
}

/// Manages one background service through the command that owns it. The app
/// never talks to the service manager itself.
public struct BackgroundCommand: Sendable, Hashable {
    public enum Target: Sendable, Hashable {
        /// The host of the checkout at this path.
        case checkout(String)
        /// This user's Computer hub, which keeps its pairings in `state`.
        case hub(state: String)
        /// This user's Computer connector.
        case connector
    }

    public let executable: URL
    public let target: Target

    public init(executable: URL, target: Target) {
        self.executable = executable
        self.target = target
    }

    /// Performs one action and returns the resulting status. Only installing
    /// the hub takes an address.
    @discardableResult
    public func perform(_ action: ServiceAction, listen: ListenAddress? = nil) async throws -> ServiceStatus {
        var arguments = ["runtime", action.rawValue]
        var directory = FileManager.default.homeDirectoryForCurrentUser
        switch target {
        case .checkout(let path):
            directory = URL(fileURLWithPath: path, isDirectory: true)
        case .hub(let state):
            arguments = ["computer", "hub", action.rawValue]
            if action == .install {
                guard let listen else { throw CommandError.invalidRequest("Enter the IP address and port the hub should listen on.") }
                arguments += ["--state", state, "--listen", listen.text]
            }
        case .connector:
            guard action != .install else {
                throw CommandError.invalidRequest("Connect this Mac with an invitation from a Computer hub.")
            }
            arguments[0] = "computer"
        }
        let output = try await ProcessRunner.run(executable, arguments: arguments, in: directory,
                                                 timeout: action == .status ? .seconds(15) : .seconds(90), limit: 64 << 10)
        if action == .status, output.status == 2 { throw BackgroundError.unsupported(executable.lastPathComponent) }
        try output.requireSuccess()
        return try output.decoded(ServiceStatus.self)
    }

    /// Pairs this Mac with the hubs that issued the invitations and runs its
    /// connector. The caller has confirmed the access this gives them.
    public func connect(_ invitations: HubInvitations, timeout: Duration = .seconds(180)) async throws -> ServiceStatus {
        guard target == .connector else { throw CommandError.invalidRequest("Only the connector takes invitations.") }
        var output = try await ProcessRunner.run(executable, arguments: ["computer", "setup", "--stdin"],
                                                 in: FileManager.default.homeDirectoryForCurrentUser,
                                                 input: invitations.input, timeout: timeout, limit: 64 << 10)
        if output.status == 2 { throw BackgroundError.unsupported(executable.lastPathComponent) }
        output.stderr = Data(HubInvitations.redact(output.stderrText).utf8)
        try output.requireSuccess()
        return try output.decoded(ServiceStatus.self)
    }
}

/// A Computer paired with this Mac's hub.
public struct PairedComputer: Sendable, Equatable, Decodable, Identifiable {
    public struct Capability: Sendable, Equatable, Decodable {
        public let name: String
        public let workspace: String
    }

    public let id: String
    public let name: String
    /// Whether it is connected to the hub now.
    public let connected: Bool
    public let capabilities: [Capability]?
}

/// A single-use pairing token. Its descriptions leave the token out, so that
/// it cannot reach a log by accident.
public struct PairingInvitation: Sendable, Equatable, CustomStringConvertible, CustomDebugStringConvertible, CustomReflectable {
    public let token: String

    package init(token: String) { self.token = token }

    public var description: String { "PairingInvitation" }
    public var debugDescription: String { description }
    public var customMirror: Mirror { Mirror(self, children: []) }
}

/// Asks the running Computer hub that keeps its pairings in `state`, whether
/// it runs as a service or in a terminal.
public struct ComputerHubCommand: Sendable, Hashable {
    public let executable: URL
    public let state: String

    public init(executable: URL, state: String) {
        self.executable = executable
        self.state = state
    }

    public func computers() async throws -> [PairedComputer] {
        try await run("computers").decoded([PairedComputer].self)
    }

    /// Issues an invitation, which the hub accepts once within ten minutes.
    public func invite(_ name: String) async throws -> PairingInvitation {
        try Callosum.require(name, "computer name")
        let output = try await run("pair", ["--name", name])
        let token = output.stdoutText.trimmingCharacters(in: .newlines)
        guard !output.stdoutTruncated, !token.isEmpty, !token.contains(where: \.isWhitespace) else { throw BackgroundError.unreadable }
        return PairingInvitation(token: token)
    }

    public func revoke(_ id: String) async throws {
        try Callosum.require(id, "computer ID")
        _ = try await run("revoke", ["--computer", id])
    }

    private func run(_ action: String, _ arguments: [String] = []) async throws -> ProcessOutput {
        let output = try await ProcessRunner.run(executable, arguments: ["computer", "hub", action, "--state", state] + arguments,
                                                 in: FileManager.default.homeDirectoryForCurrentUser, timeout: .seconds(15), limit: 1 << 20)
        try output.requireSuccess()
        return output
    }
}

private extension ProcessOutput {
    /// Only stderr is quoted: stdout may hold an invitation.
    func requireSuccess() throws {
        guard status == 0 else { throw CommandError.failed(status: status, stderr: String(stderrText.prefix(2 << 10))) }
    }

    func decoded<Value: Decodable>(_ type: Value.Type) throws -> Value {
        guard !stdoutTruncated, let value = try? JSONDecoder().decode(type, from: stdout) else { throw BackgroundError.unreadable }
        return value
    }
}
