import CallosumKit
import Foundation

struct SubagentsRoster: Equatable {
    let agents: [SavedSubagent]
    let running: Int
    let done: Int
    var other: Int { agents.count - running - done }

    init(_ agents: [SavedSubagent]) {
        self.agents = agents
        running = agents.count { $0.status == .running }
        done = agents.count { $0.status == .completed }
    }
}

/// The exact read scope of the conversation currently displayed, never the
/// previous conversation kept for Back navigation.
enum SubagentsTarget: Hashable, Sendable {
    case unsaved
    case commandUnavailable
    case conversation(executable: URL, checkout: URL, id: String)
    case standalone(executable: URL, assistantID: String)

    @MainActor static func displayed(in app: AppModel) -> Self? {
        guard !app.showingSettings else { return nil }
        if let chat = app.standaloneChat {
            // This Mac has no record of a host's chat, only perhaps one with the same ID.
            guard chat.host == nil else { return nil }
            guard let executable = app.callosum else { return .commandUnavailable }
            return .standalone(executable: executable, assistantID: chat.assistant.id)
        }
        if let chat = app.agentChats.selected {
            return target(executable: app.callosum,
                          checkout: URL(fileURLWithPath: chat.entry.workspace, isDirectory: true),
                          id: chat.conversationID)
        }
        guard let checkout = app.selectedCheckout else { return nil }
        switch app.detail {
        case .conversation(let id):
            return target(executable: app.callosum, checkout: checkout.url, id: id)
        case .newConversation:
            let local = app.followUp.flatMap { $0.checkout == checkout.path && $0.isStart ? $0.conversationID : nil }
            return target(executable: app.callosum, checkout: checkout.url,
                          id: local ?? app.composerHostedRun?.conversationID)
        default:
            return nil
        }
    }

    @MainActor static func hasActiveTurn(in app: AppModel) -> Bool {
        if let chat = app.standaloneChat { return chat.reply?.isRunning == true }
        if let chat = app.agentChats.selected { return chat.foregroundTurn != nil }
        if let run = app.composerHostedRun, run.isActive {
            // A lost stream may never deliver an end. The roster can still
            // keep refreshing if its durable read reports a running child.
            switch run.connection {
            case .lost: break
            default: return true
            }
        }
        guard let local = app.followUp, local.isRunning, local.checkout == app.selectedCheckout?.path else { return false }
        switch app.detail {
        case .conversation(let id): return local.conversationID == id
        case .newConversation: return local.isStart
        default: return false
        }
    }

    func read() async throws -> (subagents: SubagentsRead, context: ContextUsage?) {
        switch self {
        case .unsaved: return (.unsaved, nil)
        case .commandUnavailable: return (.commandUnavailable, nil)
        case .conversation(let executable, let checkout, let id):
            let tool = Callosum(executable: executable, checkout: checkout, timeout: .seconds(8))
            return try await Self.snapshot(tool.overview(of: id))
        case .standalone(let executable, let assistantID):
            let tool = Callosum(executable: executable, checkout: FileManager.default.homeDirectoryForCurrentUser,
                                timeout: .seconds(8))
            switch try await tool.assistantChatOverview(id: assistantID) {
            case .unsaved: return (.unsaved, nil)
            case .saved(let saved): return Self.snapshot(saved)
            }
        }
    }

    private static func snapshot(_ saved: SavedOverview) -> (SubagentsRead, ContextUsage?) {
        (saved.subagents.map { .loaded(SubagentsRoster($0)) } ?? .unsupported, saved.context)
    }

    private static func target(executable: URL?, checkout: URL, id: String?) -> Self {
        guard let id else { return .unsaved }
        guard let executable else { return .commandUnavailable }
        return .conversation(executable: executable, checkout: checkout, id: id)
    }
}

enum SubagentsRead: Equatable {
    case unsaved, commandUnavailable, unsupported, loaded(SubagentsRoster)

    func shouldPoll(activeTurn: Bool) -> Bool {
        switch self {
        case .commandUnavailable, .unsupported: return false
        case .unsaved: return activeTurn
        case .loaded(let roster): return activeTurn || roster.running > 0
        }
    }
}
