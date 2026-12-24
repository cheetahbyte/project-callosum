import Foundation

/// A snapshot from the runtime that will start the next turn.
public struct ModelCatalog: Sendable, Equatable {
    public struct Model: Sendable, Hashable, Decodable {
        public let upstream: String
        public let id: String
        public let efforts: [TurnModelChoice.Effort]
    }

    public struct Failure: Sendable, Equatable, Decodable {
        public let upstream: String
        public let message: String
    }

    public let upstreams: [String]
    public let models: [Model]
    public let failures: [Failure]

    /// Filter locally, retaining the runtime's order and advertised efforts.
    public func matching(_ query: String) -> [Model] {
        let term = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !term.isEmpty else { return models }
        return models.filter {
            $0.upstream.localizedCaseInsensitiveContains(term) || $0.id.localizedCaseInsensitiveContains(term)
        }
    }

    struct Response: Decodable {
        let version: Int
        let upstreams: [String]?
        let models: [Model]?
        let failures: [Failure]?
        let error: String?
    }

    private struct LoadError: LocalizedError {
        let message: String
        var errorDescription: String? { message }
    }

    public static func load(executable: URL, checkout: URL, hosted: Bool) async throws -> Self {
        let response: Response
        if hosted {
            response = try await HostBridge(executable: executable, checkout: checkout).models()
        } else {
            let output = try await ProcessRunner.run(executable, arguments: ["models", "--json"], in: checkout, limit: 16 << 20)
            guard output.status == 0 else {
                throw LoadError(message: "callosum models exited with status \(output.status).")
            }
            guard !output.stdoutTruncated else {
                throw LoadError(message: "The model catalog was too large to load.")
            }
            guard let decoded = try? JSONDecoder().decode(Response.self, from: output.stdout) else {
                throw LoadError(message: "callosum models returned an invalid catalog.")
            }
            response = decoded
        }
        return try Self(response)
    }

    init(_ response: Response) throws {
        guard response.version == 1 else {
            throw LoadError(message: "Unsupported model catalog version \(response.version). Use matching versions of callosum and the desktop app.")
        }
        if let message = response.error, !message.isEmpty {
            throw LoadError(message: message)
        }
        guard let upstreams = response.upstreams, let models = response.models, let failures = response.failures else {
            throw LoadError(message: "The model catalog was incomplete.")
        }
        (self.upstreams, self.models, self.failures) = (upstreams, models, failures)
    }
}
