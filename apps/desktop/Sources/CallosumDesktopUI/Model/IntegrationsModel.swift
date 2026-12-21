import CallosumKit
import Foundation
import Observation

/// Settings reads the registry from the local command. Only an explicit Test
/// starts a server; assignments and tool discovery are never saved in Swift.
@MainActor @Observable
final class IntegrationsModel {
    struct TestResult {
        let server: String
        let tools: [String]
    }

    @ObservationIgnored private let currentContext: @MainActor () -> AssistantsContext?
    private var loadedContext: AssistantsContext?
    private var registry: Loadable<[IntegrationServer]> = .idle
    private var discovery: TestResult?
    private var failure: String?
    private var active: Task<Void, Never>?

    var context: AssistantsContext? { currentContext() }
    var servers: Loadable<[IntegrationServer]> { loadedContext == context ? registry : .idle }
    var testResult: TestResult? { loadedContext == context ? discovery : nil }
    var actionError: String? { loadedContext == context ? failure : nil }
    var isBusy: Bool { active != nil }

    init(context: @escaping @MainActor () -> AssistantsContext?) {
        currentContext = context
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
            let tool = Callosum(executable: context.executable, checkout: context.checkout.url)
            do {
                let response = try await tool.integration(action)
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
                }
            }
        }
        active = task
        await task.value
    }
}
