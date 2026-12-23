import Foundation

/// What `callosum-review` reports for a checkout.
public struct ReviewSnapshot: Sendable, Equatable, Decodable {
    public var root: String
    public var head: String
    public var branch: String
    public var files: [ReviewFile]

    public init(root: String, head: String, branch: String, files: [ReviewFile]) {
        self.root = root
        self.head = head
        self.branch = branch
        self.files = files
    }
}

public struct ReviewFile: Sendable, Equatable, Decodable, Identifiable {
    public var path: String
    public var status: String
    public var diff: String
    /// The helper cut the diff.
    public var truncated: Bool

    public var id: String { path }

    public init(path: String, status: String, diff: String, truncated: Bool) {
        self.path = path
        self.status = status
        self.diff = diff
        self.truncated = truncated
    }
}

/// The outcome of asking the review helper. None of these is fatal.
public enum ReviewResult: Sendable, Equatable {
    case ready(ReviewSnapshot)
    /// No helper was found (nil path), or the one at `path` could not start.
    case missing(path: String?)
    /// The helper exited non-zero or timed out.
    case failed(CommandError)
    /// The helper's stdout was not the expected JSON object.
    case malformed(String)
}

public enum Review {
    /// Runs `callosum-review --cwd CHECKOUT` in the checkout.
    public static func load(helper: URL?, checkout: URL, timeout: Duration = .seconds(30)) async -> ReviewResult {
        guard let helper else { return .missing(path: nil) }
        let output: ProcessOutput
        do {
            output = try await ProcessRunner.run(helper, arguments: ["--cwd", checkout.path], in: checkout, timeout: timeout, limit: 64 << 20)
        } catch CommandError.launchFailed(let path, _) {
            return .missing(path: path)
        } catch let error as CommandError {
            return .failed(error)
        } catch {
            return .failed(.invalidRequest(error.localizedDescription))
        }
        guard output.status == 0 else {
            return .failed(.failed(status: output.status, stderr: String(output.stderrText.prefix(16 << 10))))
        }
        if output.stdoutTruncated { return .malformed("The output exceeded \(64 << 20) bytes.") }
        do {
            return .ready(try JSONDecoder().decode(ReviewSnapshot.self, from: output.stdout))
        } catch {
            return .malformed(String(describing: error))
        }
    }
}
