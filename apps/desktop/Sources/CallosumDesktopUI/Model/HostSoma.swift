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

    private struct BrowserSignIn {
        let base: URL
        let account: String
        var id: String?
    }

    private var browserSignIn: BrowserSignIn?
    private var ordinarySignInID: String?
    var browserAccount: String? { browserSignIn?.account }
    var browserServer: URL? { browserSignIn?.base }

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
        guard !isChanging, browserSignIn == nil || openSignIn == nil else { return }
        browserSignIn = nil
        ordinarySignInID = nil
        await change { command in
            let reply = try await command.connectSoma(endpoint: server.isEmpty ? nil : server)
            self.ordinarySignInID = reply.signIn?.id
            return reply
        }
    }

    /// On Macs without authority, an unattributed pending sign-in might be a
    /// browser fallback from a previous app session. Don't turn it into a peer link.
    var hasOrdinaryApprovalIntent: Bool {
        openSignIn.map { $0.id == ordinarySignInID } ?? false
    }

    func approvalPage(requireLocalIntent: Bool = false) -> URL? {
        guard let signIn = openSignIn else { return nil }
        guard let browserSignIn else {
            return !requireLocalIntent || hasOrdinaryApprovalIntent ? signIn.approvalPage : nil
        }
        // Never consult either of the host's verification URLs in this flow.
        guard !isChanging, signIn.state == .pending, signIn.mode == nil,
              signIn.id == browserSignIn.id, signIn.expiresAt.map({ $0 > .now }) == true,
              Self.browserBase(signIn.endpoint) == browserSignIn.base,
              let code = signIn.userCode, code.wholeMatch(of: /[A-Za-z0-9-]{4,32}/) != nil else { return nil }
        return browserSignIn.base.appending(path: "oauth/device")
            .appending(queryItems: [URLQueryItem(name: "user_code", value: code)])
    }

    func connectInBrowser(base: String, account: String) async {
        guard !isThisMac, !isChanging, status != nil, status?.state != .ready, openSignIn == nil else { return }
        let account = account.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let base = Self.browserBase(base), !account.isEmpty else {
            failure = "Enter your trusted Soma HTTPS base address and the account to check in your browser."
            return
        }
        ordinarySignInID = nil
        browserSignIn = BrowserSignIn(base: base, account: account)
        await change { command in
            let reply = try await command.connectSoma(endpoint: base.absoluteString)
            if let signIn = reply.signIn, !signIn.id.isEmpty, signIn.isOpen, signIn.mode == nil {
                self.browserSignIn?.id = signIn.id
            }
            return reply
        }
    }

    private static func browserBase(_ value: String) -> URL? {
        guard var parts = URLComponents(string: value.trimmingCharacters(in: .whitespacesAndNewlines),
                                        encodingInvalidCharacters: false),
              parts.scheme?.lowercased() == "https", let host = parts.percentEncodedHost, !host.isEmpty,
              !host.contains("%"), parts.user == nil, parts.password == nil, parts.query == nil, parts.fragment == nil,
              parts.port.map({ (1...65535).contains($0) }) ?? true,
              parts.percentEncodedPath.wholeMatch(of: /[A-Za-z0-9._~\/-]*/) != nil,
              !parts.percentEncodedPath.split(separator: "/").contains(where: { $0 == "." || $0 == ".." }) else { return nil }
        parts.scheme = "https"
        parts.percentEncodedHost = host.lowercased()
        if parts.port == 443 { parts.port = nil }
        while parts.percentEncodedPath.hasSuffix("/") { parts.percentEncodedPath.removeLast() }
        return parts.url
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
