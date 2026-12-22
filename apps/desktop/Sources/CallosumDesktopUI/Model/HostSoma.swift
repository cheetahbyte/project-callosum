import CallosumKit
import Foundation
import Observation

/// Connects one personal host to its user's Soma account. The host owns the
/// sign-in and keeps the token; this shows what it reports.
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
    @ObservationIgnored private let connection: @MainActor () async throws -> PersonalHostCommand

    init(retryDelay: Duration, connection: @escaping @MainActor () async throws -> PersonalHostCommand) {
        self.retryDelay = retryDelay
        self.connection = connection
    }

    /// The sign-in waiting for approval.
    var openSignIn: SomaStatus.SignIn? { status?.signIn.flatMap { $0.isOpen ? $0 : nil } }

    /// How the latest sign-in ended, unless it succeeded or is old news.
    var outcome: String? {
        guard let status, openSignIn == nil else { return nil }
        guard let signIn = status.signIn else {
            return followed == nil ? nil : "The host restarted before the sign-in was approved. Connect again."
        }
        guard signIn.id == followed || status.state != .ready else { return nil }
        return switch signIn.state {
        case .expired: "The code expired before it was approved. Connect again for a new one."
        case .denied: "The sign-in was denied in Soma."
        case .cancelled: "Sign-in cancelled."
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
            return status.source == .manual ? "Configured on the host\(account)" : "Connected\(account)"
        }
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
        await change { try await $0.connectSoma(endpoint: server.isEmpty ? nil : server) }
    }

    func cancel() async {
        guard let id = openSignIn?.id else { return }
        await change { try await $0.cancelSomaSignIn(id: id) }
    }

    func models() async throws -> ModelCatalog { try await connection().models() }

    func choose(_ choice: TurnModelChoice) async {
        guard !choice.upstream.isEmpty, !choice.model.isEmpty else { return }
        await change { try await $0.chooseSomaModel(upstream: choice.upstream, model: choice.model) }
    }

    /// The sign-in continues on the host.
    func stopFollowing() {
        reading?.cancel()
        reading = nil
    }

    private func change(_ request: @MainActor (PersonalHostCommand) async throws -> SomaStatus) async {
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
