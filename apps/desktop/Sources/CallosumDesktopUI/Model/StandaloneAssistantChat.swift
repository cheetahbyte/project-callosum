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
    /// What the next messages to a host request. A chat of this Mac uses its assistant's default.
    var modelChoice = TurnModelChoice()

    /// The project work of a host shown over the chat.
    struct ProjectResult: Identifiable {
        let work: ProjectWorkItem
        var turns: Loadable<[Turn]> = .loading
        var id: String { work.runID }
    }
    private(set) var projectResult: ProjectResult?
    @ObservationIgnored private var readingProject: Task<Void, Never>?
    /// The host was removed or its connection replaced. The chat sends it nothing more.
    private var detached = false

    /// Replies that settled while no window or panel was showing this chat.
    private(set) var unread = 0
    enum Viewer { case window, menuBar }
    @ObservationIgnored private var viewers: Set<Viewer> = []
    /// Called when replies settle unseen, with whether the latest failed.
    @ObservationIgnored var onUnreadReply: ((StandaloneAssistantChat, Bool) -> Void)?
    @ObservationIgnored var onProjectSessionStarted: (() -> Void)?
    /// Settled turns already accounted for. Nil until the first load, whose history isn't news.
    @ObservationIgnored private var knownRuns: Set<String>?

    private var savedTurns: [Turn] = []
    /// Work started from a settled turn while its command still runs, by source run.
    private var liveWork: [String: [ProjectWorkItem]] = [:]
    /// Why a turn's work couldn't all be started or reported, by source run.
    private(set) var workFailures: [String: String] = [:]
    /// Why the host could not be asked to stop the reply.
    private(set) var stopFailure: String?
    @ObservationIgnored private var workProcesses: [String: FollowUp] = [:]
    /// The runtime that owns the chat. Everything goes to it and never to another.
    enum Owner {
        case local(Callosum)
        case host(String, PersonalHostCommand)
    }
    private let owner: Owner
    @ObservationIgnored private let retryDelay: Duration
    @ObservationIgnored private let activeAssistants: () -> [Assistant]?
    @ObservationIgnored private let defaultModel: () -> TurnModelChoice
    @ObservationIgnored private var reading: Task<Void, Never>?
    @ObservationIgnored private var process: FollowUp?
    /// A message no host confirmed. Sending it again repeats its request, which
    /// the host runs at most once.
    private struct Unconfirmed {
        let draft: String
        let message: SkillCommand.Message
        let choice: TurnModelChoice
        let files: [URL]
        let requestID: String
        /// The runs saved before it was sent.
        let earlier: Set<String>
    }
    @ObservationIgnored private var unconfirmed: Unconfirmed?
    /// Reads the chat until its host reports how an unfollowed reply ended.
    @ObservationIgnored private var following: Task<Void, Never>?

    init(assistant: Assistant, owner: Owner, retryDelay: Duration = .seconds(1),
         activeAssistants: @escaping () -> [Assistant]?, defaultModel: @escaping () -> TurnModelChoice = { .init() }) {
        self.assistant = assistant
        self.owner = owner
        hostedFiles = if case .host(_, let command) = owner { HostedFiles(command: command, assistantID: assistant.id) } else { nil }
        self.retryDelay = retryDelay
        self.activeAssistants = activeAssistants
        self.defaultModel = defaultModel
    }

    /// The address of the personal host that owns the chat; nil for this Mac.
    var host: String? {
        if case .host(let address, _) = owner { address } else { nil }
    }

    /// The files a host keeps for this chat; nil for a chat of this Mac.
    @ObservationIgnored let hostedFiles: HostedFiles?

    /// Where the screenshots of this chat's turns are; nil once its host was removed.
    var evidence: EvidenceSource? {
        switch owner {
        case .local(let tool): .local(tool)
        case .host(_, let command): detached ? nil : .host(command, assistantID: assistant.id)
        }
    }

    /// The skills of the computer that owns the chat.
    var composerSkills: ComposerSkills? {
        switch owner {
        case .local(let tool): .init(executable: tool.executable, workspace: tool.checkout, userOnly: true)
        case .host(_, let command): detached ? nil : .init(host: command)
        }
    }

    private var message: SkillCommand.Message? { SkillCommand(draft: draft).message }

    /// The command of the host that owns the chat, while the chat is still its.
    private func hostCommand() throws -> PersonalHostCommand {
        guard case .host(_, let command) = owner, !detached else {
            throw CommandError.invalidRequest("This chat is no longer connected to its host.")
        }
        return command
    }

    /// The models of the host's own account.
    func models() async throws -> ModelCatalog { try await hostCommand().models() }

    /// Saves the look on the host that owns the assistant. Starts no work.
    func applyAvatar(_ avatar: AssistantAvatar) async throws {
        let command = try hostCommand()
        guard isActive == true else { throw CommandError.invalidRequest("This assistant is no longer available.") }
        try await command.setAvatar(avatar, for: assistant.id)
        guard !detached else { return }
        update(Assistant(id: assistant.id, name: assistant.name, created: assistant.created, avatar: avatar))
    }

    /// Reads work the assistant did in a project of its host, again if it is already shown.
    @discardableResult
    func openProjectWork(_ work: ProjectWorkItem) -> Task<Void, Never> {
        guard let command = try? hostCommand() else { return Task {} }
        readingProject?.cancel()
        projectResult = ProjectResult(work: work)
        let task = Task {
            let turns: Loadable<[Turn]>
            do {
                turns = .loaded(try await command.projectTurns(assistantID: assistant.id, runID: work.runID))
            } catch {
                turns = .failed(error.localizedDescription)
            }
            guard !Task.isCancelled else { return }
            projectResult?.turns = turns
        }
        readingProject = task
        return task
    }

    func closeProjectWork() {
        readingProject?.cancel()
        readingProject = nil
        if projectResult != nil { projectResult = nil }
    }

    var isActive: Bool? { detached ? nil : activeAssistants()?.contains { $0.id == assistant.id } }
    var canSend: Bool {
        isActive == true && turns.value != nil && reply?.isRunning != true &&
            message != nil
    }
    var transcript: [TranscriptRow] { TranscriptRow.rows(savedTurns, session: reply) }

    enum ReplyActivity: String {
        case thinking = "Thinking…"
        case waitingForProvider = "Waiting for the provider…"
        case typing = "Typing…"
        case working = "Working…"
        case waitingForWork = "Waiting for work…"
        case waitingForHost = "Waiting for the host…"
        case stopping = "Stopping…"

        var mascotState: BotState {
            switch self {
            case .thinking: .thinking
            case .typing, .working: .working
            case .waitingForProvider, .waitingForWork, .waitingForHost, .stopping: .waiting
            }
        }
    }

    var replyActivity: ReplyActivity? {
        guard let reply, reply.isRunning else { return nil }
        if reply.stopRequested { return .stopping }
        if host != nil, process == nil {
            if case .failed = turns { return .waitingForHost }
            return .working
        }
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
        var activity = ReplyWork()
    }

    /// The work `sourceRun` started. A live outcome wins until a reload records it.
    func work(for sourceRun: String) -> [ProjectWorkItem] {
        let live = liveWork[sourceRun] ?? []
        var items = (savedTurns.first { $0.runID == sourceRun }?.projectWork ?? []).map { saved in
            let current = live.first { $0.runID == saved.runID }
            let outcome = ProjectSessionOutcome(rawValue: saved.outcome) ?? current?.outcome
            return ProjectWorkItem(project: saved.projectName, conversationID: saved.conversationID, runID: saved.runID,
                                   workspace: saved.workspace, outcome: outcome,
                                   isRunning: outcome == nil && (saved.outcome == "running" || current?.isRunning == true),
                                   activity: current?.activity ?? ReplyWork())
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
            let news = settled.filter { !knownRuns.contains($0.runID) && $0.outcome != "cancelled" }
            unread += news.count
            if let last = news.last { onUnreadReply?(self, last.outcome != "completed") }
        }
        knownRuns = Set(settled.map(\.runID))
    }

    func update(_ assistant: Assistant) { if self.assistant != assistant { self.assistant = assistant } }

    var isWorking: Bool { replyActivity != nil || hasRunningWork }

    func hasRunningWork(in conversation: String) -> Bool {
        liveWork.values.contains { $0.contains { $0.isRunning && $0.conversationID == conversation } }
    }

    var hasRunningWork: Bool {
        liveWork.values.contains { $0.contains(where: \.isRunning) }
    }

    @discardableResult
    func reload() -> Task<Void, Never> {
        guard !detached else { return Task {} }
        reading?.cancel()
        if turns.value == nil, following == nil { turns = .loading }
        let task = Task {
            do {
                let turns = switch owner {
                case .local(let tool): try await tool.assistantChatTurns(id: assistant.id)
                case .host(_, let command): try await command.turns(assistantID: assistant.id)
                }
                guard !Task.isCancelled else { return }
                savedTurns = turns
                noteUnread(in: turns)
                self.turns = .loaded(turns)
                if host != nil { reconcile() }
            } catch {
                guard !Task.isCancelled else { return }
                turns = .failed(error.localizedDescription)
            }
            follow()
        }
        reading = task
        return task
    }

    /// Lets the host's record decide what became of a reply this app no longer streams.
    private func reconcile() {
        if let sent = unconfirmed,
           savedTurns.contains(where: {
               // The host may rename a file, so only their number identifies the message.
               $0.userMessage == sent.message.text && $0.attachments?.count ?? 0 == sent.files.count && !sent.earlier.contains($0.runID)
           }) {
            unconfirmed = nil
            reply = nil
            if draft == sent.draft, attachments == sent.files { (draft, attachments) = ("", []) }
        }
        guard process == nil else { return }
        if let last = savedTurns.last, last.outcome == "unfinished" {
            if reply?.runID == last.runID, reply?.isRunning == true { return }
            var session = FollowUpSession(conversationID: nil, isStart: false, checkout: "", text: last.userMessage ?? "")
            session.runID = last.runID
            session.answer = last.answer
            reply = session
        } else if reply?.isRunning == true {
            reply = nil
        }
    }

    private var needsFollowing: Bool {
        guard host != nil, !detached, process == nil else { return false }
        return reply?.isRunning == true || (workProcesses.isEmpty && savedTurns.contains { turn in
            turn.projectWork?.contains { $0.outcome == "running" } == true
        })
    }

    private func follow() {
        guard needsFollowing, following == nil else { return }
        following = Task { [weak self, retryDelay] in
            var delay = retryDelay
            while true {
                do { try await Task.sleep(for: delay) } catch { return }
                guard let self, needsFollowing else { break }
                await reload().value
                if case .failed = turns { delay = min(delay * 2, retryDelay * 30) } else { delay = retryDelay }
            }
            self?.following = nil
        }
    }

    @discardableResult
    func send() -> Task<Void, Never> {
        guard canSend, let message else { return Task {} }
        let original = draft, files = attachments, choice = modelChoice.trimmed
        let text = message.text
        let checkout = if case .local(let tool) = owner { tool.checkout.path } else { "" }
        var session = FollowUpSession(conversationID: nil, isStart: savedTurns.isEmpty, checkout: checkout,
                                      text: text, attachments: files)
        let requestID = if let unconfirmed, unconfirmed.message == message, unconfirmed.choice == choice, unconfirmed.files == files {
            unconfirmed.requestID
        } else {
            UUID().uuidString
        }
        let earlier = Set(savedTurns.map(\.runID))
        let child: FollowUp
        do {
            switch owner {
            case .local(let tool):
                child = try tool.assistantChat(id: assistant.id, message: text, choice: defaultModel(), skill: message.skill,
                                               attachments: files)
            case .host(_, let command):
                child = try command.chat(assistantID: assistant.id, message: text, requestID: requestID, choice: choice,
                                               skill: message.skill, attachments: files)
            }
        } catch {
            session.launchError = error.localizedDescription
            reply = session
            return Task {}
        }
        if message.skill == nil { (draft, attachments) = ("", []) }
        reply = session
        process = child
        stopFailure = nil
        unconfirmed = nil
        return Task {
            var settled: String?
            var lastNotice: String?
            for await event in child.events {
                if let source = settled {
                    // The turn is saved; this command now only reports its project work.
                    switch event {
                    case .progress(let progress):
                        if progress.kind == .notice, progress.line.hasPrefix("callosum:") { lastNotice = progress.line }
                        recordWork(progress, source: source)
                    case .exit(let status):
                        workProcesses[source] = nil
                        for index in liveWork[source]?.indices ?? 0..<0 {
                            liveWork[source]?[index].isRunning = false
                            liveWork[source]?[index].activity.finish()
                        }
                        // A host continues the work; its record tells how it ends.
                        if status != 0, host == nil { workFailures[source] = lastNotice ?? "Some work couldn’t be started or reported." }
                        await reload().value
                    case .activity(let activity):
                        for index in liveWork[source]?.indices ?? 0..<0 where liveWork[source]?[index].isRunning == true {
                            let run = liveWork[source]?[index].runID
                            liveWork[source]?[index].activity.apply(activity, root: run)
                        }
                    case .answer, .stderr: break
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
                case .activity(let activity): reply?.record(activity)
                case .stderr(let line): reply?.lines.append(.verbatim(line))
                case .exit(let status):
                    process = nil
                    if host != nil, status != 0, status != 130, reply?.hasOutcome != true {
                        // Only the connection is known to have ended.
                        if reply?.runID != nil {
                            await reload().value
                            break
                        }
                        unconfirmed = Unconfirmed(draft: original, message: message, choice: choice, files: files, requestID: requestID,
                                                  earlier: earlier)
                    }
                    reply?.work.finish()
                    reply?.exitStatus = status
                    if message.skill == nil, reply?.runID == nil, status != 0, draft.isEmpty, attachments.isEmpty {
                        (draft, attachments) = (original, files)
                    }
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
            if host == nil, !detached { onProjectSessionStarted?() }
        case .projectSessionEnd:
            guard let index = liveWork[source]?.firstIndex(where: { $0.runID == run }) else { return }
            liveWork[source]?[index].outcome = progress.fields["project_session_end"].flatMap(ProjectSessionOutcome.init(rawValue:))
            liveWork[source]?[index].isRunning = false
            liveWork[source]?[index].activity.finish()
            reload()
        default: break
        }
    }

    /// A host can stop only a reply it accepted.
    var canStop: Bool {
        guard let reply, reply.isRunning, !reply.stopRequested else { return false }
        return host == nil || reply.runID != nil
    }

    func stop() {
        guard canStop, let reply else { return }
        guard case .host(_, let command) = owner else {
            guard let process else { return }
            self.reply?.stopRequested = true
            process.stop()
            return
        }
        self.reply?.stopRequested = true
        stopFailure = nil
        Task {
            do {
                try await command.stop(assistantID: assistant.id)
            } catch {
                guard self.reply?.runID == reply.runID, self.reply?.isRunning == true else { return }
                self.reply?.stopRequested = false
                stopFailure = error.localizedDescription
            }
        }
    }

    /// No client-side Stop: an admitted reply or project run belongs to its host.
    func detach() {
        detached = true
        reading?.cancel()
        closeProjectWork()
        hostedFiles?.removeAll()
        following?.cancel()
        following = nil
        // For paired hosts, leave an in-flight command alone to finish delivery.
        guard host == nil else { return }
        process?.detach()
        for work in workProcesses.values { work.detach() }
    }
}
