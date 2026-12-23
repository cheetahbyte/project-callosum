import CallosumKit
import Foundation

/// Interprets an unsent draft without keeping a second, independent selection.
struct SkillCommand {
    struct Message: Sendable, Equatable {
        let text: String
        var skill: String?
    }

    private static let prefix = "/skill"
    let draft: String

    private var arguments: Substring? {
        guard draft.hasPrefix(Self.prefix) else { return nil }
        let rest = draft.dropFirst(Self.prefix.count)
        return rest.isEmpty || rest.first?.isWhitespace == true ? rest : nil
    }

    /// The picker operates on a name fragment, never on a message in progress.
    var query: String? {
        guard let arguments else { return nil }
        let parts = arguments.split(maxSplits: 1, whereSeparator: \.isWhitespace)
        return parts.count <= 1 ? parts.first.map(String.init) ?? "" : nil
    }

    func matches(in skills: [SkillSummary]) -> [SkillSummary] {
        guard let query else { return [] }
        return query.isEmpty ? skills : skills.filter { $0.name.localizedCaseInsensitiveContains(query) }
    }

    func completing(with skill: SkillSummary) -> String? {
        guard query != nil else { return nil }
        return "\(Self.prefix) \(skill.name) "
    }

    /// Only a plain prompt may enter the text-only steering path.
    var steeringText: String? { arguments == nil ? message?.text : nil }

    var message: Message? {
        guard let arguments else {
            return draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : Message(text: draft)
        }
        let parts = arguments.split(maxSplits: 1, whereSeparator: \.isWhitespace)
        guard parts.count == 2 else { return nil }
        let text = parts[1].trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return nil }
        return Message(text: text, skill: String(parts[0]))
    }
}

/// Both local and hosted coding use the owning checkout's offline catalog. A
/// personal host's chat uses the catalog of that host.
struct ComposerSkills: Hashable {
    private enum Source: Hashable {
        case checkout(executable: URL, workspace: URL, userOnly: Bool)
        case host(PersonalHostCommand)
    }
    private let source: Source

    init(executable: URL, workspace: URL, userOnly: Bool = false) {
        source = .checkout(executable: executable, workspace: workspace, userOnly: userOnly)
    }

    init(host: PersonalHostCommand) { source = .host(host) }

    func load() async throws -> [SkillSummary] {
        switch source {
        case .checkout(let executable, let workspace, let userOnly):
            try await Callosum(executable: executable, checkout: workspace).skills(userOnly: userOnly)
        case .host(let command): try await command.skills()
        }
    }
}
