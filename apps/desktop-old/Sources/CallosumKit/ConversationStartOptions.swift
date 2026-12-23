import Foundation

/// Overrides for the first message of an ordinary project conversation.
public struct ConversationStartOptions: Equatable, Sendable {
    public var name: String
    public var worktree: Bool
    public var branch: String
    public var revision: String
    public var machine: String
    public var requiresExplicitMachine: Bool

    public init(name: String = "", worktree: Bool = false, branch: String = "", revision: String = "", machine: String = "", requiresExplicitMachine: Bool = false) {
        self.name = name
        self.worktree = worktree
        self.branch = branch
        self.revision = revision
        self.machine = machine
        self.requiresExplicitMachine = requiresExplicitMachine
    }

    public var isDefault: Bool { !requiresExplicitMachine && arguments.isEmpty }

    public var isValid: Bool {
        guard requiresExplicitMachine else { return true }
        let components = machine.split(separator: "/", omittingEmptySubsequences: false)
        return components.count == 2 && components.allSatisfy { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    }

    var arguments: [String] {
        func flag(_ name: String, _ value: String) -> [String] {
            let value = value.trimmingCharacters(in: .whitespacesAndNewlines)
            return value.isEmpty ? [] : [name, value]
        }
        var result = flag("--name", name)
        if worktree {
            result += ["--worktree"] + flag("--branch", branch) + flag("--revision", revision)
        }
        return result + flag("--machine", machine)
    }
}
