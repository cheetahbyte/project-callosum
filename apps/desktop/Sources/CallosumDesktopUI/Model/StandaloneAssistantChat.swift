import CallosumKit
import Foundation
import Observation

@MainActor @Observable
final class StandaloneAssistantChat {
    private(set) var assistant: Assistant
    private(set) var turns: Loadable<[Turn]> = .idle
    private(set) var reply: FollowUpSession?
    var draft = ""

    private var savedTurns: [Turn] = []
    private let tool: Callosum
    @ObservationIgnored private let activeAssistants: () -> [Assistant]?
    @ObservationIgnored private let defaultModel: () -> String
    @ObservationIgnored private var reading: Task<Void, Never>?
    @ObservationIgnored private var process: FollowUp?

    init(assistant: Assistant, tool: Callosum, activeAssistants: @escaping () -> [Assistant]?,
         defaultModel: @escaping () -> String) {
        self.assistant = assistant
        self.tool = tool
        self.activeAssistants = activeAssistants
        self.defaultModel = defaultModel
    }

    var isActive: Bool? { activeAssistants()?.contains { $0.id == assistant.id } }
    var canSend: Bool {
        isActive == true && turns.value != nil && reply?.isRunning != true &&
            !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }
    var transcript: [TranscriptRow] { TranscriptRow.rows(savedTurns, session: reply) }

    var progressTitle: String? {
        guard let reply, reply.isRunning else { return nil }
        if reply.stopRequested || reply.state == "stopping" { return "Stopping…" }
        return switch reply.state {
        case "waiting": "Waiting for the provider…"
        case "streaming": "Typing…"
        default: "Working…"
        }
    }

    var failureDetail: String? {
        guard let reply, !reply.isRunning, reply.exitStatus != 0, reply.exitStatus != 130 else { return nil }
        return reply.launchError ?? reply.messages.last { $0.hasPrefix("callosum:") }
    }

    func update(_ assistant: Assistant) { self.assistant = assistant }

    @discardableResult
    func reload() -> Task<Void, Never> {
        reading?.cancel()
        if turns.value == nil { turns = .loading }
        let task = Task {
            do {
                let turns = try await tool.assistantChatTurns(id: assistant.id)
                guard !Task.isCancelled else { return }
                savedTurns = turns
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
        guard canSend else { return Task {} }
        let text = draft
        var session = FollowUpSession(conversationID: nil, isStart: savedTurns.isEmpty, checkout: tool.checkout.path, text: text)
        let child: FollowUp
        do {
            child = try tool.assistantChat(id: assistant.id, message: text, model: defaultModel())
        } catch {
            session.launchError = error.localizedDescription
            reply = session
            return Task {}
        }
        draft = ""
        reply = session
        process = child
        return Task {
            for await event in child.events {
                switch event {
                case .answer(let chunk): reply?.answer += chunk
                case .progress(let progress):
                    reply?.record(progress)
                    if progress.kind == .accepted {
                        reply?.runID = progress.runID
                        reply?.conversationID = progress.fields["conversation"]
                    } else if progress.kind == .state {
                        reply?.state = progress.fields["state"]
                    }
                case .stderr(let line): reply?.lines.append(.verbatim(line))
                case .exit(let status):
                    reply?.work.finish()
                    reply?.exitStatus = status
                    if reply?.runID == nil, status != 0, draft.isEmpty { draft = text }
                    process = nil
                    // Only the CLI knows what it saved, including after an interrupt.
                    turns = .loading
                    await reload().value
                }
            }
        }
    }

    func stop() {
        guard let process, reply?.stopRequested == false else { return }
        reply?.stopRequested = true
        process.stop()
    }
}
