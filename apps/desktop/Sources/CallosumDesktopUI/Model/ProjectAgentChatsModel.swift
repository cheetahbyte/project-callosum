import CallosumKit
import Foundation
import Observation

/// Global discovery and per-membership chat state, independent of ADE selection.
@MainActor @Observable
final class ProjectAgentChatsModel {
    private(set) var entries: Loadable<[ProjectAgentChatEntry]> = .idle
    private(set) var selected: ProjectAgentChatModel?

    @ObservationIgnored private let defaultModel: (String) -> TurnModelChoice

    init(defaultModel: @escaping (String) -> TurnModelChoice = { _ in .init() }) {
        self.defaultModel = defaultModel
    }

    private struct Key: Hashable {
        let executable: URL
        let workspace: String
        let membership: ProjectAgentChatEntry.ID
    }

    @ObservationIgnored private var executable: URL?
    @ObservationIgnored private var chats: [Key: ProjectAgentChatModel] = [:]
    @ObservationIgnored private var listing: Task<Void, Never>?

    @discardableResult
    func reload(executable: URL?) -> Task<Void, Never> {
        listing?.cancel()
        if self.executable != executable {
            close()
            entries = .idle
            self.executable = executable
        }
        guard let executable else {
            entries = .failed("Choose Callosum in Settings.")
            return Task {}
        }
        if entries.value == nil { entries = .loading }
        let tool = Callosum(executable: executable, checkout: FileManager.default.homeDirectoryForCurrentUser)
        let task = Task {
            do {
                let list = try await tool.projectAgentChats()
                guard !Task.isCancelled else { return }
                entries = .loaded(list)
                if let selected {
                    if let entry = list.first(where: { $0.id == selected.entry.id }) {
                        await open(entry).value
                    } else {
                        close()
                    }
                }
            } catch {
                guard !Task.isCancelled else { return }
                entries = .failed(error.localizedDescription)
            }
        }
        listing = task
        return task
    }

    @discardableResult
    func open(_ choice: ProjectAgentChatEntry) -> Task<Void, Never> {
        guard let executable, let entry = entries.value?.first(where: { $0.id == choice.id }) else { return Task {} }
        let key = Key(executable: executable, workspace: entry.workspace, membership: entry.id)
        let chat = chats[key] ?? ProjectAgentChatModel(entry: entry, executable: executable, defaultModel: defaultModel)
        chats[key] = chat
        chat.update(entry)
        selected = chat
        return chat.reloadTurns()
    }

    func close() { selected = nil }

    func stopAll() {
        for chat in chats.values { chat.stop() }
    }
}

@MainActor @Observable
final class ProjectAgentChatModel {
    private(set) var entry: ProjectAgentChatEntry
    private(set) var conversationID: String?
    private(set) var turns: Loadable<[Turn]> = .idle
    private(set) var reply: FollowUpSession?
    private(set) var assignment: FollowUpSession?
    private(set) var startedSessionID: String?
    private(set) var takeover: Loadable<String> = .idle
    var draft = ""
    @ObservationIgnored private let defaultModel: (String) -> TurnModelChoice
    var modelChoice: TurnModelChoice { defaultModel(entry.agentID) }

    var needsModelSelection: Bool {
        guard let reply, reply.runID == nil, reply.exitStatus != nil else { return false }
        let choice = modelChoice
        return reply.messages.contains {
            (choice.upstream.isEmpty && $0.hasPrefix("callosum: set SOMA_UPSTREAM ")) ||
            (choice.model.isEmpty && $0.hasPrefix("callosum: set SOMA_MODEL "))
        }
    }

    private let tool: Callosum
    @ObservationIgnored private var reading: Task<Void, Never>?
    @ObservationIgnored private var process: FollowUp?

    init(entry: ProjectAgentChatEntry, executable: URL, defaultModel: @escaping (String) -> TurnModelChoice) {
        self.defaultModel = defaultModel
        self.entry = entry
        conversationID = entry.conversationID
        tool = Callosum(executable: executable, checkout: URL(fileURLWithPath: entry.workspace, isDirectory: true))
    }

    func update(_ entry: ProjectAgentChatEntry) {
        self.entry = entry
        // A listing may have started before this client received acceptance.
        if conversationID == nil { conversationID = entry.conversationID }
    }

    var isBusy: Bool { reply?.isRunning == true || assignment?.isRunning == true || takeover == .loading }
    var canSend: Bool { !isBusy && !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }

    @discardableResult
    func reloadTurns() -> Task<Void, Never> {
        reading?.cancel()
        guard let conversationID else {
            turns = .loaded([])
            return Task {}
        }
        if turns.value == nil { turns = .loading }
        let task = Task {
            do {
                let saved = try await tool.turns(of: conversationID)
                guard !Task.isCancelled, self.conversationID == conversationID else { return }
                turns = .loaded(saved)
            } catch {
                guard !Task.isCancelled, self.conversationID == conversationID else { return }
                turns = .failed(error.localizedDescription)
            }
        }
        reading = task
        return task
    }

    @discardableResult
    func send() -> Task<Void, Never> {
        guard canSend else { return Task {} }
        let text = draft
        draft = ""
        return run(text, assignment: false)
    }

    @discardableResult
    func assign(_ instructions: String) -> Task<Void, Never> {
        guard !isBusy, !instructions.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return Task {} }
        return run(instructions, assignment: true)
    }

    /// Takeover runs in this chat's checkout. The runtime still checks that
    /// the chosen conversation is idle at the moment of takeover.
    func takeoverTargets(excluding dedicatedChats: Set<String>) async throws -> [ProjectThread] {
        let threads = try await tool.threads()
        let home = tool.checkout.resolvingSymlinksInPath().standardizedFileURL.path
        return threads.filter { thread in
            URL(fileURLWithPath: thread.workspace, isDirectory: true)
                .resolvingSymlinksInPath().standardizedFileURL.path == home
                && thread.id != conversationID && !dedicatedChats.contains(thread.id)
        }
    }

    @discardableResult
    func takeOver(_ fullID: String) -> Task<Void, Never> {
        let id = fullID.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !isBusy, !id.isEmpty else { return Task {} }
        let agent = entry.name
        takeover = .loading
        return Task {
            do {
                try await tool.takeOverProjectConversation(agent: agent, conversation: id)
                takeover = .loaded(id)
            } catch {
                takeover = .failed(error.localizedDescription)
            }
        }
    }

    func stop() {
        guard let process else { return }
        if reply?.isRunning == true { reply?.stopRequested = true }
        if assignment?.isRunning == true { assignment?.stopRequested = true }
        process.stop()
    }

    private func run(_ text: String, assignment isAssignment: Bool) -> Task<Void, Never> {
        let key = isAssignment ? \ProjectAgentChatModel.assignment : \ProjectAgentChatModel.reply
        var session = FollowUpSession(conversationID: nil, isStart: isAssignment || conversationID == nil,
                                      checkout: entry.workspace, text: text)
        let requestID = UUID().uuidString
        let child: FollowUp
        do {
            child = try isAssignment
                ? tool.assignProjectWork(id: requestID, agent: entry.name, instructions: text, modelChoice: modelChoice)
                : tool.projectChat(id: requestID, agent: entry.name, message: text, modelChoice: modelChoice)
        } catch {
            session.launchError = error.localizedDescription
            self[keyPath: key] = session
            if !isAssignment { draft = text }
            return Task {}
        }
        self[keyPath: key] = session
        process = child
        return Task {
            for await event in child.events {
                // Stop can update the stored session while the stream is suspended.
                guard var current = self[keyPath: key] else { continue }
                switch event {
                case .answer(let chunk): current.answer += chunk
                case .progress(let progress):
                    current.record(progress)
                    if !isAssignment, progress.kind == .projectSession,
                       progress.fields["source_run"] == current.runID {
                        startedSessionID = progress.fields["project_session"]
                    }
                    if progress.kind == .accepted {
                        current.runID = progress.runID
                        current.conversationID = progress.fields["conversation"]
                        if !isAssignment, let id = current.conversationID, id != conversationID {
                            conversationID = id
                            turns = .loaded([])
                        }
                    }
                case .stderr(let line): current.lines.append(.verbatim(line))
                case .exit(let status):
                    current.work.finish()
                    current.exitStatus = status
                }
                self[keyPath: key] = current
                if case .exit = event { break }
            }
            process = nil
            if !isAssignment {
                if self[keyPath: key]?.runID == nil, self[keyPath: key]?.exitStatus != 0, draft.isEmpty {
                    draft = text
                }
                await reloadTurns().value
            }
        }
    }
}


extension AppModel {
    func openProjectAgentSession(_ id: String, from chat: ProjectAgentChatModel) {
        guard agentChats.selected === chat else { return }
        let checkout = Checkout(path: chat.entry.workspace)
        selectCheckout(checkout, detail: .conversation(id))
    }
}
