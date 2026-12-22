import CallosumKit
import Foundation

/// Work that ended while the user was not looking at its chat.
struct WorkNotice: Equatable {
    /// The chat that did the work.
    enum Destination: Codable, Equatable {
        case conversation(id: String, checkout: String)
        case assistant(id: String, host: String?)
    }

    let title: String
    let body: String
    let destination: Destination
}

extension AppModel {
    /// Whether the main window is active and shows this chat.
    private func isViewing(conversation: String?, isStart: Bool, checkout: String) -> Bool {
        guard isWindowActive, !showingSettings, !showingAssistantChat, selectedCheckout?.path == checkout else { return false }
        if let conversation, detail == .conversation(conversation) { return true }
        // A new conversation streams in its composer until it is saved.
        return isStart && detail == .newConversation
    }

    /// Reports a finished run, unless the user is watching it. Call before opening its saved conversation.
    func noteFinished(conversation: String?, isStart: Bool, checkout: String, prompt: String?, failed: Bool) {
        guard !isViewing(conversation: conversation, isStart: isStart, checkout: checkout) else { return }
        let listed = conversation.flatMap { id in recentThreads(limit: .max).first { $0.id == id } }
        let title = listed?.thread.title ?? conversation.flatMap { titles[$0] }
            ?? prompt?.split(whereSeparator: \.isNewline).first.map { String($0.prefix(120)) } ?? "Chat"
        let project = ((listed?.project ?? checkout) as NSString).lastPathComponent
        onWorkFinished?(WorkNotice(title: title, body: failed ? "Couldn’t finish in \(project)." : "Finished in \(project).",
                                   destination: .conversation(id: conversation ?? "", checkout: checkout)))
    }

    /// Reports an assistant's reply. The chat already knows that nobody was viewing it.
    func noteReply(in chat: StandaloneAssistantChat, failed: Bool) {
        onWorkFinished?(WorkNotice(title: chat.assistant.name, body: failed ? "Couldn’t finish its work." : "Sent you a reply.",
                                   destination: .assistant(id: chat.assistant.id, host: chat.host)))
    }

    /// Opens the chat a notification is about.
    @discardableResult
    func open(_ destination: WorkNotice.Destination) -> Task<Void, Never> {
        switch destination {
        case .assistant(let id, nil):
            return openStandaloneChat(id)
        case .assistant(let id, let address?):
            guard let host = personalHosts.host(address) else { return Task {} }
            return openHostedChat(id, on: host)
        case .conversation(let id, let checkout):
            if let thread = recentThreads(limit: .max).first(where: { $0.id == id }) {
                settingsPage = nil
                closeAssistantChat()
                return openRecentThread(thread)
            }
            return selectCheckout(Checkout(path: checkout), detail: id.isEmpty ? .newConversation : .conversation(id))
        }
    }

    /// Whether a chat listed under this project is working.
    func isWorking(project: String) -> Bool {
        threads(of: project).contains { isWorking(conversation: $0.id) }
    }

    /// Kept apart from the streaming sessions, so that only starting and ending updates the sidebar.
    func updateWorkingConversations() {
        var working = Set(hostedRuns.filter(\.isWorking).compactMap(\.conversationID))
        if let followUp, followUp.isRunning, let id = followUp.conversationID { working.insert(id) }
        guard working != workingConversations else { return }
        let started = working.subtracting(workingConversations)
        workingConversations = working
        // A new conversation needs its row while it works, not only once it ends.
        let listed = Set(recentThreads(limit: .max).map(\.id))
        if !started.isSubset(of: listed) { _ = reloadProjectThreads() }
    }
}

extension HostedRun {
    /// Known to be in progress. A run the app lost track of may have ended.
    var isWorking: Bool {
        if case .lost = connection { return false }
        return phase == .sending || isActive
    }
}
