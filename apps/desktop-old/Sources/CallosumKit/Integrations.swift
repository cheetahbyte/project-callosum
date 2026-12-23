import Foundation

package struct IntegrationServer: Decodable, Equatable, Sendable, Identifiable {
    package let name: String
    package let assistantIDs: [String]
    package var id: String { name }

    private enum CodingKeys: String, CodingKey {
        case name
        case assistantIDs = "assistant_ids"
    }
}

package struct IntegrationsView: Decodable, Sendable {
    package let servers: [IntegrationServer]
    package let tools: [String]
}

package enum IntegrationAction: Sendable {
    case list, add(URL), test(String), remove(String)
    case assign(String, assistantID: String), unassign(String, assistantID: String)

    fileprivate var arguments: [String] {
        switch self {
        case .list: ["list"]
        case .add(let file): ["add", file.path]
        case .test(let server): ["test", server]
        case .remove(let server): ["remove", server]
        case .assign(let server, let id): ["assign", server, id]
        case .unassign(let server, let id): ["unassign", server, id]
        }
    }
}

extension Callosum {
    package func integration(_ action: IntegrationAction) async throws -> IntegrationsView {
        var limit = timeout
        if case .test = action {
            // Allow the runtime's maximum 60-second startup plus process overhead.
            limit = max(limit, .seconds(70))
        }
        let output = try await ProcessRunner.run(
            executable, arguments: ["integration"] + action.arguments, in: checkout, timeout: limit)
        guard output.status == 0 else {
            throw CommandError.failed(status: output.status, stderr: String(output.stderrText.prefix(16 << 10)))
        }
        return try ReadJSON.decode(IntegrationsView.self, from: output)
    }
}
