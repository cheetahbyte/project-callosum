import Foundation

/// Offline provider setup as resolved by the runtime for the selected checkout.
public struct ProviderReadiness: Decodable, Equatable, Sendable {
    public enum Setting: String, Decodable, Sendable {
        case url = "SOMA_URL"
        case token = "SOMA_TOKEN"
        case upstream = "SOMA_UPSTREAM"
        case model = "SOMA_MODEL"
    }

    public let configured: Bool
    public let missing: [Setting]
    public let model: String
    public let upstream: String
}

extension Callosum {
    /// Reads setup without contacting the provider or surfacing raw diagnostics.
    public func readiness() async throws -> ProviderReadiness {
        try Task.checkCancellation()
        let output = try await ProcessRunner.run(
            executable, arguments: ["read", "readiness"], in: checkout, timeout: timeout, limit: 64 << 10)
        guard output.status == 0 else { throw CommandError.failed(status: output.status, stderr: "") }
        return try ReadJSON.decode(ProviderReadiness.self, from: output)
    }
}
