import CallosumKit
import Foundation
import Observation

@MainActor @Observable
final class ProviderSetupModel {
    struct Request: Equatable {
        let checkout: URL?
        let executable: URL?
        var revision = 0
    }

    static func settingsRequest(for app: AppModel, revision: Int = 0) -> Request {
        let checkout = app.agentChats.selected.map { URL(fileURLWithPath: $0.entry.workspace, isDirectory: true) }
            ?? app.selectedCheckout?.url
        return Request(checkout: checkout, executable: app.resolved[.callosum], revision: revision)
    }

    enum Status: Equatable {
        case noCheckout, noExecutable, checking, loaded(ProviderReadiness), unavailable
    }

    @ObservationIgnored private var loadID: UUID?
    private var activeRequest: Request?
    private var result: Status = .checking
    private let read: @Sendable (Callosum) async throws -> ProviderReadiness

    init(read: @escaping @Sendable (Callosum) async throws -> ProviderReadiness = { try await $0.readiness() }) {
        self.read = read
    }

    func status(for request: Request) -> Status {
        guard request.checkout != nil else { return .noCheckout }
        guard request.executable != nil else { return .noExecutable }
        return activeRequest == request ? result : .checking
    }

    func load(_ request: Request) async {
        guard !Task.isCancelled else { return }
        let id = UUID()
        loadID = id
        activeRequest = request
        result = .checking
        guard let checkout = request.checkout, let tool = request.executable else { return }

        let next: Status
        do {
            next = .loaded(try await read(Callosum(executable: tool, checkout: checkout)))
        } catch {
            // Never show subprocess diagnostics or errors derived from configuration.
            next = .unavailable
        }
        guard !Task.isCancelled, loadID == id else { return }
        result = next
    }
}
