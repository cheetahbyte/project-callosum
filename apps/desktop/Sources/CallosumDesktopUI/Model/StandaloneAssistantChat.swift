import BotMascot
import CallosumKit
import Foundation
import Observation

@MainActor @Observable
final class StandaloneAssistantChat {
    private(set) var assistant: Assistant
    private(set) var turns: Loadable<[Turn]> = .idle
    private(set) var reply: FollowUpSession?
    var draft = ""
    /// Files to send with the draft.
    var attachments: [URL] = []

    /// Replies that settled while no window or panel was showing this chat.
    private(set) var unread = 0
    enum Viewer { case window, menuBar }
    @ObservationIgnored private var viewers: Set<Viewer> = []
    /// Settled turns already accounted for. Nil until the first load, whose history isn't news.
    @ObservationIgnored private var knownRuns: Set<String>?

    private var savedTurns: [Turn] = []
    /// Work started from a settled turn while its command still runs, by source run.
    private var liveWork: [String: [ProjectWorkItem]] = [:]
    /// Why a turn's work couldn't all be started or reported, by source run.
    private(set) var workFailures: [String: String] = [:]
    @ObservationIgnored private var workProcesses: [String: FollowUp] = [:]
    private let tool: Callosum
    @ObservationIgnored private let activeAssistants: () -> [Assistant]?
    @ObservationIgnored private let defaultModel: () -> TurnModelChoice
    @ObservationIgnored private var reading: Task<Void, Never>?
    @ObservationIgnored private var process: FollowUp?

    init(assistant: Assistant, tool: Callosum, activeAssistants: @escaping () -> [Assistant]?,
         defaultModel: @escaping () -> TurnModelChoice) {
        self.assistant = assistant
        self.tool = tool
        self.activeAssistants = activeAssistants
        self.defaultModel = defaultModel
    }

    var composerSkills: ComposerSkills { .init(executable: tool.executable, workspace: tool.checkout, userOnly: true) }

    var isActive: Bool? { activeAssistants()?.contains { $0.id == assistant.id } }
    var canSend: Bool {
        isActive == true && turns.value != nil && reply?.isRunning != true &&
            SkillCommand(draft: draft).message != nil
    }
    var transcript: [TranscriptRow] { TranscriptRow.rows(savedTurns, session: reply) }

    enum ReplyActivity: String {
        case thinking = "Thinking…"
        case waitingForProvider = "Waiting for the provider…"
        case typing = "Typing…"
        case working = "Working…"
        case waitingForWork = "Waiting for work…"
        case stopping = "Stopping…"

        var mascotState: BotState {
            switch self {
            case .thinking: .thinking
            case .typing, .working: .working
            case .waitingForProvider, .waitingForWork, .stopping: .waiting
            }
        }
    }

    var replyActivity: ReplyActivity? {
        guard let reply, reply.isRunning else { return nil }
        if reply.stopRequested { return .stopping }
        return switch reply.state {
        case nil, "requesting": .thinking
        case "waiting": .waitingForProvider
        case "streaming": .typing
        case "idle": .waitingForWork
        case "stopping": .stopping
        default: .working // Running a tool, or a phase a newer command introduced.
        }
    }

    var toolbarMascotState: BotState {
        replyActivity?.mascotState ?? (hasRunningWork ? .working : .idle)
    }

    var failureDetail: String? {
        guard let reply, !reply.isRunning, reply.exitStatus != 0, reply.exitStatus != 130 else { return nil }
        return reply.launchError ?? reply.messages.last { $0.hasPrefix("callosum:") }
    }

    /// One assignment of a turn: saved state, or live state while its command runs.
    struct ProjectWorkItem: Equatable {
        let project: String
        let conversationID: String
        let runID: String
        var workspace: String?
        var outcome: ProjectSessionOutcome?
        var isRunning: Bool
    }

    /// The work `sourceRun` started. A live outcome wins until a reload records it.
    func work(for sourceRun: String) -> [ProjectWorkItem] {
        let live = liveWork[sourceRun] ?? []
        var items = (savedTurns.first { $0.runID == sourceRun }?.projectWork ?? []).map { saved in
            let current = live.first { $0.runID == saved.runID }
            let outcome = ProjectSessionOutcome(rawValue: saved.outcome) ?? current?.outcome
            return ProjectWorkItem(project: saved.projectName, conversationID: saved.conversationID, runID: saved.runID,
                                   workspace: saved.workspace, outcome: outcome,
                                   isRunning: outcome == nil && (saved.outcome == "running" || current?.isRunning == true))
        }
        for item in live where !items.contains(where: { $0.runID == item.runID }) { items.append(item) }
        return items.sorted { $0.project < $1.project }
    }

    func setViewed(_ viewed: Bool, by viewer: Viewer) {
        if viewed { viewers.insert(viewer) } else { viewers.remove(viewer) }
        if viewed, unread != 0 { unread = 0 }
    }

    private func noteUnread(in turns: [Turn]) {
        let settled = turns.filter { !$0.outcome.isEmpty && $0.outcome != "unfinished" }
        if let knownRuns, viewers.isEmpty {
            // The user stopped a cancelled turn, so it is no news.
            unread += settled.count { !knownRuns.contains($0.runID) && $0.outcome != "cancelled" }
        }
        knownRuns = Set(settled.map(\.runID))
    }

    func update(_ assistant: Assistant) { if self.assistant != assistant { self.assistant = assistant } }

    var hasRunningWork: Bool {
        liveWork.values.contains { $0.contains(where: \.isRunning) }
    }

    @discardableResult
    func reload() -> Task<Void, Never> {
        reading?.cancel()
        if turns.value == nil { turns = .loading }
        let task = Task {
            do {
                let turns = try await tool.assistantChatTurns(id: assistant.id)
                guard !Task.isCancelled else { return }
                savedTurns = turns
                noteUnread(in: turns)
                self.turns = .loaded(turns)
            } catch {
                guard !Task.isCancelled else { return }
                turns = .failed(error.localizedDescription)
            }
        }
        reading = task
        return task
    }

    @discardableResult
    func send() -> Task<Void, Never> {
        guard canSend, let message = SkillCommand(draft: draft).message else { return Task {} }
        let original = draft, files = attachments
        let text = message.text
        var session = FollowUpSession(conversationID: nil, isStart: savedTurns.isEmpty, checkout: tool.checkout.path, text: text,
                                      attachments: files)
        let child: FollowUp
        do {
            child = try tool.assistantChat(id: assistant.id, message: text, choice: defaultModel(), skill: message.skill,
                                           attachments: files)
        } catch {
            session.launchError = error.localizedDescription
            reply = session
            return Task {}
        }
        if message.skill == nil { (draft, attachments) = ("", []) }
        reply = session
        process = child
        return Task {
            var settled: String?
            var lastNotice: String?
            for await event in child.events {
                if let source = settled {
                    // The turn is saved; this command now only reports its project work.
                    switch event {
                    case .progress(let progress): recordWork(progress, source: source)
                    case .stderr(let line): if line.hasPrefix("callosum:") { lastNotice = line }
                    case .exit(let status):
                        workProcesses[source] = nil
                        for index in liveWork[source]?.indices ?? 0..<0 { liveWork[source]?[index].isRunning = false }
                        if status != 0 { workFailures[source] = lastNotice ?? "Some work couldn’t be started or reported." }
                        await reload().value
                    case .answer: break
                    }
                    continue
                }
                switch event {
                case .answer(let chunk): reply?.answer += chunk
                case .progress(let progress):
                    reply?.record(progress)
                    if progress.kind == .accepted {
                        if message.skill != nil, draft == original { (draft, attachments) = ("", []) }
                        reply?.runID = progress.runID
                        reply?.conversationID = progress.fields["conversation"]
                    } else if progress.kind == .state {
                        reply?.state = progress.fields["state"]
                    } else if progress.kind == .projectSession, let source = reply?.runID,
                              progress.fields["source_run"] == source {
                        // Free the composer: the user can keep talking while work runs.
                        reply?.work.finish()
                        reply?.exitStatus = 0
                        settled = source
                        process = nil
                        workProcesses[source] = child
                        recordWork(progress, source: source)
                        reload()
                    }
                case .stderr(let line): reply?.lines.append(.verbatim(line))
                case .exit(let status):
                    reply?.work.finish()
                    reply?.exitStatus = status
                    if message.skill == nil, reply?.runID == nil, status != 0, draft.isEmpty, attachments.isEmpty {
                        (draft, attachments) = (original, files)
                    }
                    process = nil
                    // Only the CLI knows what it saved, including after an interrupt.
                    turns = .loading
                    await reload().value
                }
            }
        }
    }

    private func recordWork(_ progress: CallosumKit.Progress, source: String) {
        guard progress.fields["source_run"] == source, let run = progress.runID, !run.isEmpty else { return }
        switch progress.kind {
        case .projectSession:
            guard let id = progress.fields["project_session"], !id.isEmpty,
                  liveWork[source]?.contains(where: { $0.runID == run }) != true else { return }
            liveWork[source, default: []].append(ProjectWorkItem(project: progress.fields["project"] ?? "Project",
                                                                 conversationID: id, runID: run, isRunning: true))
        case .projectSessionEnd:
            guard let index = liveWork[source]?.firstIndex(where: { $0.runID == run }) else { return }
            liveWork[source]?[index].outcome = progress.fields["project_session_end"].flatMap(ProjectSessionOutcome.init(rawValue:))
            liveWork[source]?[index].isRunning = false
            reload()
        default: break
        }
    }

    func stop() {
        guard let process, reply?.stopRequested == false else { return }
        reply?.stopRequested = true
        process.stop()
    }

    /// Stops the turn and any project work its commands still run, as on quit.
    func stopAll() {
        stop()
        for work in workProcesses.values { work.stop() }
    }
}
