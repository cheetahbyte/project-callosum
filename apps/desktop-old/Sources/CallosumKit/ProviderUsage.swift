import Foundation

/// Usage windows reported by the selected runtime, without starting a turn.
public enum ProviderUsage {
    public struct Window: Sendable, Equatable, Decodable {
        public let api: String
        public let name: String
        public let usedPercent: Double
        public let windowMinutes: Int
        public let observedAt: Int64
        public let resetsAt: Int64

        package init(api: String, name: String, usedPercent: Double, windowMinutes: Int, observedAt: Int64, resetsAt: Int64) {
            self.api = api
            self.name = name
            self.usedPercent = usedPercent
            self.windowMinutes = windowMinutes
            self.observedAt = observedAt
            self.resetsAt = resetsAt
        }
    }

    public enum LoadError: Error, Equatable, Sendable {
        case unavailable
        case invalidReply
    }

    struct Response: Decodable {
        let windows: [Window]
        let failed: Bool

        private enum CodingKeys: String, CodingKey { case version, windows, error }
        private struct WindowKey: Hashable { let api: String; let name: String }

        init(from decoder: Decoder) throws {
            let fields = try decoder.container(keyedBy: CodingKeys.self)
            guard try fields.decode(Int.self, forKey: .version) == 1 else { throw LoadError.invalidReply }
            windows = try fields.decode([Window].self, forKey: .windows)
            failed = fields.contains(.error)
            if failed {
                _ = try fields.decode(String.self, forKey: .error)
                guard windows.isEmpty else { throw LoadError.invalidReply }
            }
            var keys: Set<WindowKey> = []
            for window in windows {
                guard !window.api.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                      !window.name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                      window.usedPercent.isFinite, (0...100).contains(window.usedPercent),
                      window.windowMinutes > 0,
                      keys.insert(WindowKey(api: window.api, name: window.name)).inserted
                else { throw LoadError.invalidReply }
            }
        }
    }

    /// Empty is a successful lookup. Transport and result failures expose no helper diagnostics.
    public static func load(executable: URL, checkout: URL, hosted: Bool) async throws -> [Window] {
        try Task.checkCancellation()
        let response: Response
        do {
            if hosted {
                response = try await HostBridge(executable: executable, checkout: checkout).usage()
            } else {
                let output = try await ProcessRunner.run(executable, arguments: ["usage", "--json"], in: checkout, limit: 16 << 20)
                guard output.status == 0 else { throw LoadError.unavailable }
                guard !output.stdoutTruncated else { throw LoadError.invalidReply }
                response = try JSONDecoder().decode(Response.self, from: output.stdout)
            }
        } catch {
            try Task.checkCancellation()
            switch error {
            case let error as LoadError: throw error
            case is DecodingError, HostBridgeError.protocolViolation: throw LoadError.invalidReply
            default: throw LoadError.unavailable
            }
        }
        try Task.checkCancellation()
        guard !response.failed else { throw LoadError.unavailable }
        return response.windows
    }
}
