import CallosumKit
import Foundation
import Observation

/// The runtime whose servers a registry lists.
enum IntegrationsSource: Equatable {
    case local(AssistantsContext)
    case host(address: String, executable: URL)
}

/// Settings reads the registry from the command of the runtime that owns it.
/// Only an explicit Test starts a server; assignments and tool discovery are
/// never saved in Swift.
@MainActor @Observable
final class IntegrationsModel {
    struct TestResult {
        let server: String
        let tools: [String]
    }

    @ObservationIgnored private let currentContext: @MainActor () -> IntegrationsSource?
    /// Reaches the personal host that owns the registry; nil for this Mac's.
    @ObservationIgnored private let connection: (@MainActor () async throws -> PersonalHostCommand)?
    private var loadedContext: IntegrationsSource?
    private var registry: Loadable<[IntegrationServer]> = .idle
    private var discovery: TestResult?
    private var failure: String?
    private var active: Task<Void, Never>?

    var context: IntegrationsSource? { currentContext() }
    var servers: Loadable<[IntegrationServer]> { loadedContext == context ? registry : .idle }
    var testResult: TestResult? { loadedContext == context ? discovery : nil }
    var actionError: String? { loadedContext == context ? failure : nil }
    var isBusy: Bool { active != nil }

    init(context: @escaping @MainActor () -> AssistantsContext?) {
        currentContext = { context().map(IntegrationsSource.local) }
        connection = nil
    }

    init(host address: String, executable: @escaping @MainActor () -> URL?,
         connection: @escaping @MainActor () async throws -> PersonalHostCommand) {
        currentContext = { executable().map { .host(address: address, executable: $0) } }
        self.connection = connection
    }

    private func perform(_ action: IntegrationAction, in context: IntegrationsSource) async throws -> IntegrationsView {
        switch context {
        case .local(let place):
            return try await Callosum(executable: place.executable, checkout: place.checkout.url).integration(action)
        case .host:
            guard let connection else { throw CancellationError() }
            return try await connection().integration(action)
        }
    }

    func reload() async {
        // If a committed click is still running, read its result before
        // refreshing. Navigation never cancels a user-requested change.
        while let active { await active.value }
        guard !Task.isCancelled else { return }
        await run(.list)
    }

    func add(_ file: URL) async {
        guard file.isFileURL, file.path.hasPrefix("/") else { return }
        let hasAccess = file.startAccessingSecurityScopedResource()
        defer { if hasAccess { file.stopAccessingSecurityScopedResource() } }
        await run(.add(file))
    }

    func test(_ server: String) async {
        guard servers.value?.contains(where: { $0.name == server }) == true else { return }
        await run(.test(server))
    }

    func remove(_ server: String) async {
        guard servers.value?.contains(where: { $0.name == server }) == true else { return }
        await run(.remove(server))
    }

    func setAssignment(_ server: String, assigned: Bool, assistantID: String) async {
        guard let entry = servers.value?.first(where: { $0.name == server }),
              entry.assistantIDs.contains(assistantID) != assigned else { return }
        await run(assigned ? .assign(server, assistantID: assistantID) : .unassign(server, assistantID: assistantID))
    }

    private func run(_ action: IntegrationAction) async {
        guard let context, !isBusy else { return }
        if loadedContext != context { registry = .idle }
        loadedContext = context
        failure = nil
        discovery = nil
        if case .list = action, registry.value == nil { registry = .loading }
        let task = Task {
            defer { active = nil }
            do {
                let response = try await perform(action, in: context)
                guard self.context == context else { return }
                if case .test(let server) = action {
                    discovery = TestResult(server: server, tools: response.tools)
                } else {
                    registry = .loaded(response.servers)
                }
            } catch {
                guard self.context == context else { return }
                if case .list = action {
                    registry = .failed(error.localizedDescription)
                } else {
                    failure = error.localizedDescription
                    // A host may have done it although its answer was lost.
                    if case .host = context, let now = try? await perform(.list, in: context), self.context == context {
                        registry = .loaded(now.servers)
                    }
                }
            }
        }
        active = task
        await task.value
    }
}
