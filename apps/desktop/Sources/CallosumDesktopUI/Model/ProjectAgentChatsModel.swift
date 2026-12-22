import CallosumKit
import Foundation
import Observation

/// Global discovery and per-membership chat state, independent of ADE selection.
@MainActor @Observable
final class ProjectAgentChatsModel {
    private(set) var entries: Loadable<[ProjectAgentChatEntry]> = .idle
    private(set) var selected: ProjectAgentChatModel?

    @ObservationIgnored private let defaultModel: (String) -> TurnModelChoice

    @ObservationIgnored var onWorkEnded: ((String, String) -> Void)?

    /// The chat that follows the session's run, for its live work and Stop.
    func monitor(runID: String, checkout: String) -> ProjectAgentChatModel? {
        chats.first { key, chat in
            key.executable == executable && key.workspace == checkout && chat.isMonitoring(runID: runID)
        }?.value
    }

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
        chat.onWorkEnded = { [weak self] id in
            guard let self, self.executable == executable else { return }
            self.onWorkEnded?(key.workspace, id)
        }
        chats[key] = chat
        chat.update(entry)
        selected = chat
        return chat.reloadTurns()
    }

    func close() {
        if selected != nil { selected = nil } // nil over nil would still notify observers
    }

    func stopAll() {
        for chat in chats.values { chat.stopAll() }
    }
}

@MainActor @Observable
final class ProjectAgentChatModel {
    private(set) var entry: ProjectAgentChatEntry
    private(set) var conversationID: String?
    private(set) var turns: Loadable<[Turn]> = .idle
    private(set) var reply: FollowUpSession?
    private var pendingAssignment: FollowUpSession?
    private(set) var assignments: [FollowUpSession] = []
    var assignment: FollowUpSession? { pendingAssignment ?? assignments.last }
    var assignmentCards: [FollowUpSession] { assignments + [pendingAssignment].compactMap { $0 } }
    var foregroundTurn: FollowUpSession? {
        [reply, pendingAssignment].compactMap { $0 }.first(where: \.isRunning)
    }
    private var settledReplies: [FollowUpSession] = []
    private var workSessions: [String: WorkSession] = [:]

    struct WorkSession {
        let conversationID: String
        let runID: String
        var outcome: ProjectSessionOutcome?
        var isMonitoring = false
        var stopRequested = false
        var work = ReplyWork()
    }

    var transcript: [TranscriptRow] {
        var rows = TranscriptRow.rows(turns.value ?? [], session: nil)
        for local in settledReplies + [reply].compactMap({ $0 }) {
            if let run = local.runID, let index = rows.firstIndex(where: { $0.saved?.runID == run }) {
                rows[index].local = local
            } else {
                rows.append(TranscriptRow(saved: nil, local: local))
            }
        }
        return rows
    }

    @ObservationIgnored var onWorkEnded: ((String) -> Void)?

    /// The live work of a separate session this chat follows.
    func monitoredWork(runID: String) -> (work: ReplyWork, answer: String, stopRequested: Bool)? {
        if let session = workSessions.values.first(where: { $0.runID == runID && $0.isMonitoring }) {
            return (session.work, "", session.stopRequested)
        }
        return assignments.first { $0.runID == runID && $0.isRunning }.map { ($0.work, $0.answer, $0.stopRequested) }
    }

    func stopMonitoredWork(runID: String) {
        if let source = workSessions.first(where: { $0.value.runID == runID && $0.value.isMonitoring })?.key { stopWork(from: source) }
        if let index = assignments.firstIndex(where: { $0.runID == runID && $0.isRunning }) { stopAssignment(at: index) }
    }

    func isMonitoring(runID: String) -> Bool {
        workSessions.values.contains { $0.runID == runID && $0.isMonitoring } ||
            assignments.contains { $0.runID == runID && $0.isRunning }
    }

    func workSession(for sourceRun: String) -> WorkSession? {
        let live = workSessions[sourceRun]
        if let saved = turns.value?.first(where: { $0.runID == sourceRun })?.projectSession {
            if let raw = saved.outcome, let outcome = ProjectSessionOutcome(rawValue: raw) {
                return WorkSession(conversationID: saved.conversationID, runID: saved.runID, outcome: outcome)
            }
            return live ?? WorkSession(conversationID: saved.conversationID, runID: saved.runID)
        }
        return live
    }
    private(set) var takeover: Loadable<String> = .idle
    var draft = ""
    /// Files to send with the draft.
    var attachments: [URL] = []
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
    @ObservationIgnored private var assignmentProcesses: [Int: FollowUp] = [:]
    @ObservationIgnored private var workProcesses: [String: FollowUp] = [:]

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

    var composerSkills: ComposerSkills { .init(executable: tool.executable, workspace: tool.checkout) }

    var isBusy: Bool { foregroundTurn != nil || takeover == .loading }
    var canSend: Bool { !isBusy && SkillCommand(draft: draft).message != nil }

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
        guard canSend, let message = SkillCommand(draft: draft).message else { return Task {} }
        let files = attachments
        if message.skill == nil { (draft, attachments) = ("", []) }
        return run(message.text, assignment: false, skill: message.skill, files: files)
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
        if pendingAssignment?.isRunning == true { pendingAssignment?.stopRequested = true }
        process.stop()
    }

    func stopWork(from sourceRun: String) {
        guard let child = workProcesses[sourceRun], var work = workSession(for: sourceRun),
              work.isMonitoring, !work.stopRequested else { return }
        work.stopRequested = true
        workSessions[sourceRun] = work
        child.stop()
    }

    func stopAssignment(at index: Int) {
        guard let child = assignmentProcesses[index], !assignments[index].stopRequested else { return }
        assignments[index].stopRequested = true
        child.stop()
    }

    func stopAll() {
        stop()
        for index in Array(assignmentProcesses.keys) { stopAssignment(at: index) }
        for sourceRun in Array(workProcesses.keys) { stopWork(from: sourceRun) }
    }

    private func run(_ text: String, assignment isAssignment: Bool, skill: String? = nil, files: [URL] = []) -> Task<Void, Never> {
        let original = draft
        let key = isAssignment ? \ProjectAgentChatModel.pendingAssignment : \ProjectAgentChatModel.reply
        var session = FollowUpSession(conversationID: nil, isStart: isAssignment || conversationID == nil,
                                      checkout: entry.workspace, text: text, attachments: files)
        let requestID = UUID().uuidString
        let child: FollowUp
        do {
            child = try isAssignment
                ? tool.assignProjectWork(id: requestID, agent: entry.name, instructions: text, modelChoice: modelChoice)
                : tool.projectChat(id: requestID, agent: entry.name, message: text, modelChoice: modelChoice, skill: skill,
                                   attachments: files)
        } catch {
            session.launchError = error.localizedDescription
            if isAssignment { assignments.append(session) }
            else {
                reply = session
                if skill == nil { (draft, attachments) = (text, files) }
            }
            return Task {}
        }
        self[keyPath: key] = session
        process = child
        return Task {
            // After acceptance this command belongs to work, not the composer.
            var settledIndex: Int?
            var assignmentIndex: Int?
            for await event in child.events {
                if let index = assignmentIndex {
                    switch event {
                    case .answer(let chunk): assignments[index].answer += chunk
                    case .progress(let progress): assignments[index].record(progress)
                    case .activity(let activity): assignments[index].record(activity)
                    case .stderr(let line): assignments[index].lines.append(.verbatim(line))
                    case .exit(let status):
                        assignments[index].work.finish()
                        assignments[index].exitStatus = status
                        assignmentProcesses[index] = nil
                        if let id = assignments[index].conversationID { onWorkEnded?(id) }
                    }
                    continue
                }
                if let index = settledIndex, let sourceRun = settledReplies[index].runID {
                    switch event {
                    case .answer(let chunk):
                        // The answer pipe may lag behind the acceptance on stderr.
                        settledReplies[index].answer += chunk
                    case .progress(let progress):
                        if progress.kind == .projectSessionEnd, progress.fields["source_run"] == sourceRun,
                           let raw = progress.fields["project_session_end"],
                           let outcome = ProjectSessionOutcome(rawValue: raw),
                           var work = workSessions[sourceRun], work.runID == progress.runID, work.isMonitoring {
                            work.outcome = outcome
                            work.isMonitoring = false
                            work.work.finish()
                            workSessions[sourceRun] = work
                            onWorkEnded?(work.conversationID)
                        }
                    case .exit:
                        if let work = workSessions[sourceRun], work.isMonitoring {
                            workSessions[sourceRun]?.isMonitoring = false
                            workSessions[sourceRun]?.work.finish()
                            onWorkEnded?(work.conversationID)
                        }
                        workProcesses[sourceRun] = nil
                        // The assignment settles before the assistant's report is saved.
                        // Read the originating chat after the command finishes both.
                        await reloadTurns().value
                    case .activity(let activity):
                        let run = workSessions[sourceRun]?.runID
                        workSessions[sourceRun]?.work.apply(activity, root: run)
                    case .stderr:
                        break
                    }
                    continue
                }
                // Stop can update the stored session while the stream is suspended.
                guard var current = self[keyPath: key] else { continue }
                switch event {
                case .answer(let chunk): current.answer += chunk
                case .progress(let progress):
                    current.record(progress)
                    if !isAssignment, progress.kind == .projectSession,
                       let sourceRun = current.runID, progress.fields["source_run"] == sourceRun,
                       let id = progress.fields["project_session"], !id.isEmpty,
                       let run = progress.runID, !run.isEmpty {
                        current.work.finish()
                        current.exitStatus = 0
                        settledIndex = settledReplies.count
                        settledReplies.append(current)
                        workSessions[sourceRun] = WorkSession(conversationID: id, runID: run,
                                                              isMonitoring: true, stopRequested: current.stopRequested)
                        workProcesses[sourceRun] = child
                        self[keyPath: key] = nil
                        process = nil
                        reloadTurns()
                        continue
                    }
                    if progress.kind == .accepted {
                        if skill != nil, draft == original { (draft, attachments) = ("", []) }
                        current.runID = progress.runID
                        current.conversationID = progress.fields["conversation"]
                        if isAssignment, let run = current.runID, !run.isEmpty,
                           let id = current.conversationID, !id.isEmpty {
                            let index = assignments.count
                            assignmentIndex = index
                            assignments.append(current)
                            assignmentProcesses[index] = child
                            pendingAssignment = nil
                            process = nil
                            continue
                        }
                        if !isAssignment, let id = current.conversationID, id != conversationID {
                            conversationID = id
                            turns = .loaded([])
                        }
                    }
                case .activity(let activity): current.record(activity)
                case .stderr(let line): current.lines.append(.verbatim(line))
                case .exit(let status):
                    current.work.finish()
                    current.exitStatus = status
                }
                self[keyPath: key] = current
                if case .exit = event { break }
            }
            guard settledIndex == nil, assignmentIndex == nil else { return }
            process = nil
            if isAssignment {
                if let refused = pendingAssignment {
                    assignments.append(refused)
                    pendingAssignment = nil
                }
            } else {
                if skill == nil, self[keyPath: key]?.runID == nil, self[keyPath: key]?.exitStatus != 0,
                   draft.isEmpty, attachments.isEmpty {
                    (draft, attachments) = (text, files)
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
