import Foundation

/// Explicit overrides for one turn. Empty names and nil effort leave the
/// choice to the runtime (including the saved target on resume).
public struct TurnModelChoice: Codable, Equatable, Sendable {
    public enum Effort: String, Codable, CaseIterable, Sendable {
        case `default`, off, minimal, low, medium, high, xhigh
    }

    public var upstream: String
    public var model: String
    public var effort: Effort?

    public init(upstream: String = "", model: String = "", effort: Effort? = nil) {
        self.upstream = upstream
        self.model = model
        self.effort = effort
    }

    public var trimmed: Self {
        Self(upstream: upstream.trimmingCharacters(in: .whitespacesAndNewlines),
             model: model.trimmingCharacters(in: .whitespacesAndNewlines), effort: effort)
    }

    var arguments: [String] {
        let choice = trimmed
        var flags: [String] = []
        if !choice.upstream.isEmpty { flags += ["--upstream", choice.upstream] }
        if !choice.model.isEmpty { flags += ["--model", choice.model] }
        if let effort { flags += ["--effort", effort.rawValue] }
        return flags
    }
}
