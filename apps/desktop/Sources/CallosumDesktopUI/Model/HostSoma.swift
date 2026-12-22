import CallosumKit
import Foundation
import Observation

/// The address of the Soma server used last, offered wherever none is known.
/// It holds no credential and connects nothing by itself.
@MainActor final class SomaServerSuggestion {
    private static let key = "somaServer"
    private let defaults: UserDefaults

    init(defaults: UserDefaults) { self.defaults = defaults }

    var address: String? {
        get { defaults.string(forKey: Self.key).flatMap { SomaStatus.webPage($0) == nil ? nil : $0 } }
        set {
            guard let newValue, SomaStatus.webPage(newValue) != nil else { return }
            defaults.set(newValue, forKey: Self.key)
        }
    }
}

/// Connects one runtime, this Mac's or a personal host's, to its user's Soma
/// account. The runtime owns the sign-in and keeps the token; this shows what
/// it reports.
@MainActor @Observable
final class HostSoma {
    private(set) var status: SomaStatus?
    /// Why the latest request to the host failed.
    private(set) var failure: String?
    private(set) var isChanging = false
    /// The Soma server to connect to. Blank keeps the one the host uses.
    var endpoint = ""

    /// The sign-in followed in this session, to report how it ended.
    private var followed: String?
    @ObservationIgnored private var reading: Task<Void, Never>?
    @ObservationIgnored private let retryDelay: Duration
    @ObservationIgnored private let connection: @MainActor () async throws -> any SomaCommand
    @ObservationIgnored private let suggestion: SomaServerSuggestion?
    /// Whether an open sign-in disappeared without an end.
    private var lost = false
    /// Whether this is the runtime of this Mac, which works without Soma as a
    /// client of personal hosts.
    let isThisMac: Bool

    init(retryDelay: Duration, isThisMac: Bool = false, suggestion: SomaServerSuggestion? = nil,
         connection: @escaping @MainActor () async throws -> any SomaCommand) {
        self.retryDelay = retryDelay
        self.isThisMac = isThisMac
        self.suggestion = suggestion
        self.connection = connection
    }

    /// The sign-in waiting for approval.
    var openSignIn: SomaStatus.SignIn? { status?.signIn.flatMap { $0.isOpen ? $0 : nil } }

    /// How the latest sign-in ended, unless it succeeded or is old news.
    var outcome: String? {
        guard let status, openSignIn == nil else { return nil }
        guard let signIn = status.signIn else {
            return !lost ? nil : "\(isThisMac ? "Callosum" : "The host") restarted before the sign-in was approved. Connect again."
        }
        guard signIn.id == followed || status.state != .ready else { return nil }
        return switch signIn.state {
        case .expired: "The code expired before it was approved. Connect again for a new one."
        case .denied: "The sign-in was denied in Soma."
        case .cancelled: signIn.message.map { "Sign-in cancelled. \($0)." } ?? "Sign-in cancelled."
        case .failed: signIn.message.map { "Sign-in failed: \($0)." } ?? "Sign-in failed."
        case .connected, .starting, .pending: nil
        }
    }

    var summary: String {
        guard let status else { return failure == nil ? "Checking…" : "Unknown" }
        switch status.state {
        case .missing: return "Not connected"
        case .unchecked: return "Waiting for approval"
        case .rejected: return "Soma no longer accepts this connection. Connect again."
        case .unavailable: return status.message ?? "Soma can’t be reached"
        case .ready:
            let account = status.user.flatMap { $0.isEmpty ? nil : " as \($0)" } ?? ""
            return status.source == .manual ? "\(isThisMac ? "Configured by the environment or a settings file" : "Configured on the host")\(account)" : "Connected\(account)"
        }
    }

    /// What the user has to know about a connection that was removed.
    var notice: String? { status?.state == .missing || status?.state == .ready ? status?.message : nil }

    var isConnected: Bool { status?.source == .connection }

    /// The default model of new work and where it comes from.
    var modelName: String {
        guard let status else { return "" }
        let names = [status.upstream, status.model].compactMap { $0 }.filter { !$0.isEmpty }
        guard names.count == 2 else {
            return status.knowsAccountDefault ? "Choose a default in your Soma account, or a model here." : "Choose a model before chatting."
        }
        let effort = status.effort.flatMap { $0.isEmpty || $0 == "default" ? nil : " · \($0)" } ?? ""
        let origin = switch status.modelSource {
        case "account": " (Soma account default)"
        case "connection": " (chosen for \(isThisMac ? "this Mac" : "this host"))"
        case "env", "user", "project": " (environment or settings file)"
        default: ""
        }
        return names.joined(separator: "/") + effort + origin
    }

    /// Only a connection made here has a model that can be changed here.
    var canChooseModel: Bool { status?.source == .connection && status?.state == .ready && !isChanging }

    @discardableResult
    func reload() -> Task<Void, Never> {
        guard !isChanging else { return Task {} }
        return follow()
    }

    func connect() async {
        let server = endpoint.trimmingCharacters(in: .whitespacesAndNewlines)
        // Other users of this Mac can see the arguments of a command.
        if let url = URLComponents(string: server), url.user != nil || url.password != nil || url.query != nil || url.fragment != nil {
            failure = "Enter only the server’s address, without a name, password or query."
            return
        }
        await change { try await $0.connectSoma(endpoint: server.isEmpty ? nil : server) }
    }

    func cancel() async {
        guard let id = openSignIn?.id else { return }
        await change { try await $0.cancelSomaSignIn(id: id) }
    }

    func models() async throws -> ModelCatalog { try await connection().models() }

    func choose(_ choice: TurnModelChoice) async {
        let followsAccount = choice.trimmed == .init() && status?.knowsAccountDefault == true
        guard followsAccount || !choice.upstream.isEmpty && !choice.model.isEmpty else { return }
        await change { try await $0.chooseSomaModel(choice) }
    }

    /// Forgets the runtime's connection and revokes only its own token.
    func disconnect() async {
        guard isConnected else { return }
        await change { try await $0.disconnectSoma() }
    }

    /// The sign-in continues on the host.
    func stopFollowing() {
        reading?.cancel()
        reading = nil
    }

    private func change(_ request: @MainActor (any SomaCommand) async throws -> SomaStatus) async {
        guard !isChanging else { return }
        stopFollowing()
        isChanging = true
        do {
            show(try await request(try await connection()))
            isChanging = false
            if openSignIn != nil { follow(after: retryDelay) }
        } catch {
            // The host may have done it anyway, so its record is read again.
            isChanging = false
            await follow().value
            failure = error.localizedDescription
        }
    }

    private func show(_ status: SomaStatus) {
        if endpoint.isEmpty || endpoint == self.status?.endpoint { endpoint = status.endpoint ?? endpoint }
        if endpoint.isEmpty { endpoint = suggestion?.address ?? "" }
        if status.source == .connection, status.state == .ready { suggestion?.address = status.endpoint }
        lost = status.signIn == nil && (lost || openSignIn != nil)
        self.status = status
        failure = nil
        if let open = openSignIn { followed = open.id }
    }

    /// Reads the status, and goes on in the background while a sign-in is open.
    /// The returned task ends with the first answer.
    @discardableResult
    private func follow(after delay: Duration? = nil) -> Task<Void, Never> {
        stopFollowing()
        let task = Task {
            if let delay { do { try await Task.sleep(for: delay) } catch { return } }
            var next = retryDelay
            do {
                let status = try await connection().soma()
                guard !Task.isCancelled else { return }
                show(status)
            } catch {
                guard !Task.isCancelled else { return }
                failure = error.localizedDescription
                next = min((delay ?? retryDelay) * 2, retryDelay * 15)
            }
            if openSignIn != nil { follow(after: next) }
        }
        reading = task
        return task
    }
}
