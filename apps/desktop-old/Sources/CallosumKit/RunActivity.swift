import Foundation

/// A private live preview of a run, requested by this app for work it starts.
/// The runtime bounds it and hides obvious secrets. Keep it in memory only.
public struct RunActivity: Sendable, Equatable, Decodable {
    public struct Usage: Sendable, Equatable, Decodable {
        public var input: Int
        public var output: Int
        public var cacheRead: Int
        public var cacheWrite: Int

        public init(input: Int, output: Int, cacheRead: Int = 0, cacheWrite: Int = 0) {
            (self.input, self.output, self.cacheRead, self.cacheWrite) = (input, output, cacheRead, cacheWrite)
        }

        private enum CodingKeys: String, CodingKey {
            case input, output, cacheRead = "cache_read", cacheWrite = "cache_write"
        }
    }

    public struct Operation: Sendable, Equatable, Decodable {
        public var id: String
        public var tool: String
        public var action: String?
        /// "started", "running" or "finished".
        public var phase: String
        public var outcome: String?
        public var elapsedMS: Int64?
        public var shellStatus: String?
        public var exitCode: Int?
        public var command: String?
        public var cwd: String?
        public var path: String?
        /// The latest output.
        public var stdout: String?
        public var stderr: String?
        public var truncated: Bool?

        private enum CodingKeys: String, CodingKey {
            case id, tool, action, phase, outcome, elapsedMS = "elapsed_ms", shellStatus = "shell_status", exitCode = "exit_code"
            case command, cwd, path, stdout, stderr, truncated
        }
    }

    /// Nil for an ephemeral run.
    public var run: String?
    /// Set for delegated work.
    public var parentRun: String?
    /// Totals of `run` so far; nil when this previews an operation.
    public var requests: Int?
    /// Nil until the provider reported any.
    public var usage: Usage?
    public var usagePartial: Bool?
    public var operation: Operation?

    private enum CodingKeys: String, CodingKey {
        case run, parentRun = "parent_run", requests, usage, usagePartial = "usage_partial", operation
    }

    static let prefix = "activity {"
    /// Asks the command for previews. An older command ignores it.
    static let environment = ["CALLOSUM_ACTIVITY": "stderr"]

    init?(line: String) {
        guard line.hasPrefix(Self.prefix),
              let value = try? JSONDecoder().decode(Self.self, from: Data(line.dropFirst(Self.prefix.count - 1).utf8)) else { return nil }
        self = value
    }
}
