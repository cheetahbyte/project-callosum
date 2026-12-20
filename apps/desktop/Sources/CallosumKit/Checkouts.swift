import Foundation

/// A working tree the app can run commands in.
public struct Checkout: Sendable, Hashable, Identifiable {
    public var path: String
    /// The commit checked out, if known.
    public var head: String?
    /// The branch without `refs/heads/`, or nil when detached or unknown.
    public var branch: String?
    public var isDetached: Bool
    public var isBare: Bool
    public var isLocked: Bool
    public var isPrunable: Bool

    public var id: String { path }
    public var url: URL { URL(fileURLWithPath: path, isDirectory: true) }

    public init(
        path: String, head: String? = nil, branch: String? = nil, isDetached: Bool = false,
        isBare: Bool = false, isLocked: Bool = false, isPrunable: Bool = false
    ) {
        self.path = path
        self.head = head
        self.branch = branch
        self.isDetached = isDetached
        self.isBare = isBare
        self.isLocked = isLocked
        self.isPrunable = isPrunable
    }
}

public enum Checkouts {
    /// The worktrees reported by `git worktree list --porcelain` run in
    /// `directory`. A directory outside a repository, a failing or missing
    /// git, or unreadable output yields the directory as the only checkout.
    public static func list(
        in directory: URL, git: URL = URL(fileURLWithPath: "/usr/bin/git"), timeout: Duration = .seconds(10)
    ) async -> [Checkout] {
        let fallback = [Checkout(path: directory.path)]
        guard let output = try? await ProcessRunner.run(git, arguments: ["worktree", "list", "--porcelain"], in: directory, timeout: timeout),
              output.status == 0
        else { return fallback }
        let checkouts = parse(output.stdoutText)
        return checkouts.isEmpty ? fallback : checkouts
    }

    static func parse(_ porcelain: String) -> [Checkout] {
        var checkouts: [Checkout] = []
        for line in porcelain.split(separator: "\n", omittingEmptySubsequences: false) {
            let (key, value) = line.firstIndex(of: " ").map { (line[..<$0], String(line[line.index(after: $0)...])) } ?? (line[...], "")
            if key == "worktree" {
                checkouts.append(Checkout(path: value))
                continue
            }
            guard !checkouts.isEmpty else { continue }
            switch key {
            case "HEAD": checkouts[checkouts.count - 1].head = value
            case "branch":
                checkouts[checkouts.count - 1].branch = value.hasPrefix("refs/heads/") ? String(value.dropFirst("refs/heads/".count)) : value
            case "detached": checkouts[checkouts.count - 1].isDetached = true
            case "bare": checkouts[checkouts.count - 1].isBare = true
            case "locked": checkouts[checkouts.count - 1].isLocked = true
            case "prunable": checkouts[checkouts.count - 1].isPrunable = true
            default: break
            }
        }
        return checkouts
    }
}
