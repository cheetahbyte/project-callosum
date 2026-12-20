import Foundation

/// A second checkout that `callosum workspace create` added for parallel work.
public struct CreatedWorkspace: Sendable, Equatable, Decodable {
    public var path: String
    public var base: String
    public var source: String

    public init(path: String, base: String, source: String) {
        self.path = path
        self.base = base
        self.source = source
    }
}

extension Callosum {
    /// Runs `callosum workspace create` in the checkout: the command adds a
    /// clean, detached linked worktree of the checkout's `HEAD`, which
    /// `Checkouts.list` then reports. It runs no agent and contacts no model.
    /// Checking out a large repository can take a while, hence its own limit.
    /// - Throws: `CommandError` for a refusal, timeout or launch failure, or
    ///   `ReadError` for output that is not the expected versioned JSON.
    public func createWorkspace(timeout: Duration = .seconds(300)) async throws -> CreatedWorkspace {
        let output = try await ProcessRunner.run(executable, arguments: ["workspace", "create"], in: checkout, timeout: timeout)
        guard output.status == 0 else {
            throw CommandError.failed(status: output.status, stderr: String(output.stderrText.prefix(16 << 10)))
        }
        return try ReadJSON.decode(CreatedWorkspace.self, from: output)
    }
}
