import CallosumKit
import Foundation
import Observation

/// Selection and loaded state of the app. Everything it shows comes from the
/// `callosum` command, `callosum-review` and `git`; it stores only the chosen
/// directory and binary paths and the remembered model choice.
@MainActor @Observable
public final class AppModel {
    static let projectsKey = "projects"
    private static let modelChoiceKey = "defaultTurnModelChoice"
    static func binaryKey(_ binary: Binary) -> String { "binary.\(binary.rawValue)" }

    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private let environment: [String: String]
    @ObservationIgnored private let git: URL
    @ObservationIgnored private let hostCredentials: (any HostCredentialStore)?

    /// Chosen project directories, in the order they were added.
    public private(set) var projects: [String]
    /// Binary paths set in the app.
    public private(set) var binaryPaths: [Binary: String]
    /// The binaries found, by the kit's lookup order.
    public private(set) var resolved: [Binary: URL] = [:]

    public private(set) var selectedProject: String?
    public private(set) var checkouts: Loadable<[Checkout]> = .idle
    public private(set) var projectThreads: Loadable<[ProjectThread]> = .idle
    public private(set) var selectedCheckout: Checkout?
    /// What the inspector beside the conversation shows.
    public var inspectorTab: InspectorTab = .review {
        didSet { updateInboxVisibility(wasVisible: isInspectorShown && oldValue == .inbox) }
    }
    public var isInspectorShown = false {
        didSet { updateInboxVisibility(wasVisible: oldValue && inspectorTab == .inbox) }
    }
    private var isInboxVisible: Bool { isInspectorShown && inspectorTab == .inbox }
    public private(set) var conversations: Loadable<[ConversationSummary]> = .idle
    public private(set) var review: Loadable<ReviewResult> = .idle
    public private(set) var inbox: Loadable<[InboxItem]> = .idle
    /// The saved runs of the selected checkout across its conversations,
    /// read from the command's history.
    public private(set) var timeline: Loadable<Timeline> = .idle
    /// Run IDs learned this session, newest first, by checkout path.
    public private(set) var knownRuns: [String: [String]] = [:]

    public private(set) var detail: Detail?
    public private(set) var turns: Loadable<[Turn]> = .idle
    public private(set) var run: Loadable<RunRecord> = .idle
    public private(set) var fileRuns: Loadable<[PathChange]> = .idle

    /// Unsent text by composer, kept in memory while the user switches
    /// between conversations and checkouts.
    public internal(set) var drafts: [ComposerKey: String] = [:]
    var draftAttachments: [ComposerKey: [URL]] = [:]
    private var composerModelChoices: [ComposerKey: TurnModelChoice] = [:]
    private var defaultModelChoice: TurnModelChoice
    private var assistantModelChoices: [String: TurnModelChoice]
    /// First lines of prompts seen this session, by conversation ID, in
    /// memory only: the conversation list carries no title.
    public private(set) var titles: [String: String] = [:]
    /// The conversation, or new-conversation composer, a file or run was
    /// opened from in the selected checkout.
    public private(set) var returnDetail: Detail?
    /// Set when the composer should take keyboard focus; the view clears it.
    public var wantsComposerFocus = false
    private struct ForegroundChat {
        let origin: ComposerKey
        let order: Int
        var session: FollowUpSession
        var awaitingWorktree: Bool
        var showsInOrigin = true
    }

    private var foregroundChats: [UUID: ForegroundChat] = [:] { didSet { updateWorkingConversations() } }
    private var foregroundOrder = 0
    private var startOptions: [ComposerKey: ConversationStartOptions] = [:]
    public var followUp: FollowUpSession? { foregroundChatID.flatMap { foregroundChats[$0]?.session } }

    private var foregroundChatID: UUID? {
        guard let key = composerKey else { return nil }
        return foregroundChats.filter { _, chat in
            if let id = key.conversation {
                return !chat.awaitingWorktree && chat.session.conversationID == id && Self.sameDirectory(chat.session.checkout, key.checkout)
            }
            return chat.origin == key && chat.showsInOrigin
        }.max { $0.value.order < $1.value.order }?.key
    }

    var workingForegroundConversations: [String] {
        foregroundChats.values.filter { $0.session.isRunning && !$0.awaitingWorktree }.compactMap { $0.session.conversationID }
    }

    func ownsForegroundRun(_ run: String, checkout: String) -> Bool {
        foregroundChats.values.contains {
            $0.session.runID == run && !$0.awaitingWorktree && Self.sameDirectory($0.session.checkout, checkout)
        }
    }

    var composerStartOptions: ConversationStartOptions {
        get { composerKey.flatMap { startOptions[$0] } ?? .init() }
        set { if let key = composerKey, key.conversation == nil { startOptions[key] = newValue } }
    }
    /// Whether the open panel for a new project is shown.
    public var isAddingProject = false
    /// The latest second checkout the user asked for, from creation to result.
    public private(set) var workspaceCreation: Loadable<CreatedWorkspace> = .idle

    /// Host availability by checkout path.
    public internal(set) var hosts: [String: HostAvailability] = [:]
    /// Why the latest listing of a checkout's active runs failed after its
    /// host answered, by checkout path; cleared by a listing that succeeds.
    public internal(set) var hostListFailures: [String: String] = [:]
    /// Hosted runs the app started or found this session, in every checkout,
    /// oldest first.
    public internal(set) var hostedRuns: [HostedRun] = [] { didSet { updateWorkingConversations() } }
    /// Conversations with a run in progress that this app started or follows.
    var workingConversations: Set<String> = []
    /// Whether the main window is the active one; its view sets it.
    @ObservationIgnored var isWindowActive = false
    /// Called when work ends that the user was not watching.
    @ObservationIgnored var onWorkFinished: ((WorkNotice) -> Void)?
    /// Persistent assistants of the selected checkout (see `AssistantsModel`).
    @ObservationIgnored public private(set) lazy var assistants = AssistantsModel { [unowned self] in assistantSettingsContext }
    @ObservationIgnored private(set) lazy var integrations = IntegrationsModel { [weak self] in
        guard let self, let tool = callosum else { return nil }
        // Without a selected workspace, use macOS's empty system directory.
        // Home and the temp root may contain the registry or picked definition.
        return AssistantsContext(executable: tool, checkout: settingsCheckout ?? Checkout(path: "/var/empty"))
    }

    private var settingsCheckout: Checkout? {
        agentChats.selected.map { Checkout(path: $0.entry.workspace) } ?? selectedCheckout
    }

    private var assistantSettingsContext: AssistantsContext? {
        guard let tool = callosum else { return nil }
        let checkout = settingsCheckout
        return AssistantsContext(executable: tool,
                                 checkout: checkout ?? Checkout(path: FileManager.default.homeDirectoryForCurrentUser.path),
                                 canWork: checkout != nil)
    }

    @ObservationIgnored private(set) lazy var agentChats: ProjectAgentChatsModel = {
        let chats = ProjectAgentChatsModel { [unowned self] id in assistantModelChoice(id) }
        chats.onWorkEnded = { [weak self] checkout, id in
            guard let self else { return }
            invalidateTurns(ComposerKey(checkout: checkout, conversation: id))
            guard selectedCheckout?.path == checkout, detail == .conversation(id) else { return }
            _ = reloadDetail()
        }
        return chats
    }()

    private(set) var standaloneChat: StandaloneAssistantChat?
    private var standaloneChats: [String: StandaloneAssistantChat] = [:]
    @ObservationIgnored private var standaloneExecutable: URL?

    var showingAssistantChat: Bool { standaloneChat != nil || agentChats.selected != nil }

    @discardableResult
    func reloadAssistantChats() -> Task<Void, Never> {
        if standaloneExecutable != callosum {
            stopStandaloneChats()
            standaloneChats.removeAll()
            standaloneChat = nil
            standaloneExecutable = callosum
        }
        let listing = assistants.reload()
        let hostListings = personalHosts.reload()
        let chat = standaloneChat
        return Task {
            // An unreachable host must not delay a local chat.
            await (chat?.host == nil ? listing : hostListings).value
            if let chat, standaloneChat === chat, chat.isActive == true { await chat.reload().value }
            await listing.value
            await hostListings.value
        }
    }

    @ObservationIgnored private lazy var somaServer = SomaServerSuggestion(defaults: defaults)
    @ObservationIgnored private var localSoma: LocalSoma?
    /// The Soma account of this Mac's own runtime. Paired hosts have theirs.
    @ObservationIgnored private(set) lazy var soma = HostSoma(
        retryDelay: hostReconnectDelay, isThisMac: true, suggestion: somaServer
    ) { [weak self] in
        guard let self, let tool = callosum else { throw CommandError.invalidRequest("Choose Callosum in Settings.") }
        if let localSoma, localSoma.executable == tool { return localSoma }
        localSoma?.stop()
        let command = LocalSoma(executable: tool)
        localSoma = command
        return command
    }

    /// The runtimes on other computers this Mac is paired with.
    @ObservationIgnored private(set) lazy var personalHosts: PersonalHostsModel = {
        let hosts = PersonalHostsModel(
            store: hostCredentials, defaults: defaults, retryDelay: hostReconnectDelay, suggestion: somaServer
        ) { [weak self] in
            self?.callosum
        } onDrop: { [weak self] address in
            if self?.standaloneChat?.host == address { self?.closeStandaloneChat() }
            if case .hostedAssistant(address, _) = self?.settingsPage { self?.settingsPage = .connections }
        }
        hosts.onUnreadReply = { [weak self] in self?.noteReply(in: $0, failed: $1) }
        return hosts
    }()

    /// The services of this Mac that run without the app, all opt-in.
    @ObservationIgnored private(set) lazy var background = BackgroundServicesModel(retryDelay: hostReconnectDelay) { [weak self] in
        guard let self, let callosum else { return nil }
        return .init(callosum: callosum, checkout: selectedCheckout.flatMap { $0.isUsable ? $0.path : nil }, hubState: hubState)
    } hostChanged: { [weak self] path, running in
        await self?.hostServiceChanged(in: path, running: running)
    }

    /// Where runs of this Mac look for a Computer hub: `computers` in the
    /// data directory. The command refuses a relative data directory.
    private var hubState: String? {
        let home = environment["CALLOSUM_HOME"].flatMap { $0.isEmpty ? nil : $0 }
            ?? FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent(".callosum").path
        return home.hasPrefix("/") ? URL(fileURLWithPath: home).appendingPathComponent("computers").path : nil
    }

    /// Reopens the main window from outside SwiftUI's scenes, which set it.
    @ObservationIgnored var openMainWindow: (() -> Void)?

    /// The one chat of an active assistant, shared by the main window and the
    /// menu bar. Getting it does not show it.
    func standaloneChat(for id: String) -> StandaloneAssistantChat? {
        guard let executable = callosum, executable == standaloneExecutable,
              let assistant = assistants.assistants.value?.first(where: { $0.id == id }) else { return nil }
        let tool = Callosum(executable: executable, checkout: FileManager.default.homeDirectoryForCurrentUser)
        let chat = standaloneChats[id] ?? StandaloneAssistantChat(assistant: assistant, owner: .local(tool)) { [weak self] in
            guard let self, self.callosum == executable else { return nil }
            return self.assistants.assistants.value
        } defaultModel: { [weak self] in
            self?.assistantModelChoice(id) ?? .init()
        }
        if standaloneChats[id] == nil {
            chat.onUnreadReply = { [weak self] in self?.noteReply(in: $0, failed: $1) }
            standaloneChats[id] = chat
        }
        chat.update(assistant)
        return chat
    }

    /// Replies of an assistant not seen yet, if its chat was used since launch.
    func unreadReplies(for id: String) -> Int { standaloneChats[id]?.unread ?? 0 }

    /// Whether an assistant is replying or has project work running. `host` is nil for this Mac.
    func isAssistantWorking(_ id: String, host: String?) -> Bool {
        guard let host else { return standaloneChats[id]?.isWorking == true }
        return personalHosts.host(host)?.isWorking(id) == true
    }

    /// Whether a conversation has work in progress, started here or by an assistant on this Mac.
    func isWorking(conversation id: String) -> Bool {
        workingConversations.contains(id) || standaloneChats.values.contains { $0.hasRunningWork(in: id) }
    }

    struct MenuBarTarget: Identifiable, Equatable {
        let assistant: Assistant
        let host: String?
        /// What the user calls the host.
        var hostTitle: String?
        // Preserve the saved IDs of local choices across upgrades.
        var id: String { host.map { "host:\($0)/\(assistant.id)" } ?? assistant.id }
        var label: String { (hostTitle ?? host).map { "\(assistant.name) — \($0)" } ?? assistant.name }
    }

    var menuBarTargets: [MenuBarTarget] {
        let local = (assistants.assistants.value ?? []).map { MenuBarTarget(assistant: $0, host: nil) }
        return local + personalHosts.hosts.flatMap { host in
            (host.assistants.value ?? []).map { MenuBarTarget(assistant: $0, host: host.address, hostTitle: personalHosts.title(of: host.address)) }
        }
    }

    func menuBarTarget(_ chosen: String) -> MenuBarTarget? {
        let targets = menuBarTargets
        if let match = targets.first(where: { $0.id == chosen }) { return match }
        // Never reinterpret a missing selection as a different runtime.
        if chosen.hasPrefix("host:") { return nil }
        return targets.first { $0.host == nil }
    }

    func menuBarAssistant(_ chosen: String) -> Assistant? { menuBarTarget(chosen)?.assistant }

    func menuBarChat(_ target: MenuBarTarget) -> StandaloneAssistantChat? {
        if let address = target.host {
            return personalHosts.hosts.first { $0.address == address }?.chat(for: target.assistant.id)
        }
        return standaloneChat(for: target.assistant.id)
    }

    func menuBarUnread(_ target: MenuBarTarget) -> Int {
        if let address = target.host {
            return personalHosts.hosts.first { $0.address == address }?.unreadReplies(for: target.assistant.id) ?? 0
        }
        return unreadReplies(for: target.assistant.id)
    }

    func openMenuBarChat(_ target: MenuBarTarget) {
        if let chat = menuBarChat(target) { _ = show(chat) }
    }

    @discardableResult
    func openStandaloneChat(_ id: String) -> Task<Void, Never> {
        standaloneChat(for: id).map(show) ?? Task {}
    }

    /// Opens the chat of an assistant that lives on a personal host.
    @discardableResult
    func openHostedChat(_ id: String, on host: PersonalHost) -> Task<Void, Never> {
        host.chat(for: id).map(show) ?? Task {}
    }

    private func show(_ chat: StandaloneAssistantChat) -> Task<Void, Never> {
        settingsPage = nil
        cancelResultOpen()
        agentChats.close()
        standaloneChat = chat
        wantsComposerFocus = true
        return chat.reload()
    }

    func closeStandaloneChat() {
        // Observation reports nil over nil as a change, which would re-render the window.
        if standaloneChat != nil { standaloneChat = nil }
    }

    func closeAssistantChat() {
        closeStandaloneChat()
        agentChats.close()
    }

    func stopStandaloneChats() {
        for chat in standaloneChats.values { chat.stopAll() }
    }

    /// Lets commands record cancellation instead of orphaning them. Only local
    /// runs, children of this app, are stopped: hosted runs belong to their host
    /// and continue; only following them ends.
    public func prepareToQuit() {
        for id in Array(processes.keys) { stopFollowUp(id) }
        detachHostedRuns()
        assistants.stopTrigger()
        agentChats.stopAll()
        stopStandaloneChats()
        personalHosts.detach()
        soma.stopFollowing()
        localSoma?.stop()
        background.leave()
    }

    func assistantModelChoice(_ id: String) -> TurnModelChoice {
        assistantModelChoices[id] ?? .init()
    }

    func setAssistantModelChoice(_ choice: TurnModelChoice, for id: String) {
        let choice = choice.trimmed
        assistantModelChoices[id] = choice == .init() ? nil : choice
        defaults.set(try? JSONEncoder().encode(assistantModelChoices), forKey: "assistantModelChoices")
    }

    enum SettingsPage: Equatable {
        case general, connections, assistants, integrations
        /// An assistant of a personal host. Its ID means nothing without the host.
        case hostedAssistant(host: String, id: String)
    }
    var settingsPage: SettingsPage?
    var showingSettings: Bool { settingsPage != nil }

    func setIntegration(_ server: String, assigned: Bool, for assistant: Assistant) async {
        guard assistants.selected == assistant.name, assistants.detail.value?.assistant.id == assistant.id else { return }
        await integrations.setAssignment(server, assigned: assigned, assistantID: assistant.id)
    }

    /// Where a new assistant is created: the address of a personal host, or nil for this Mac.
    var newAssistantHost: String?

    var canCreateAssistant: Bool {
        guard let address = newAssistantHost else { return assistants.canCreate }
        return callosum != nil && personalHosts.host(address)?.isCreating == false
            && !assistants.newName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    /// Creates the assistant at the chosen destination and shows its settings.
    /// A host that is gone or refuses never makes it one of this Mac.
    func createAssistant() async {
        guard canCreateAssistant else { return }
        guard let address = newAssistantHost else { return await assistants.create().value }
        guard let host = personalHosts.host(address) else { return }
        let draft = assistants.newName
        let name = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard await host.create(named: name) else { return }
        if assistants.newName == draft { assistants.newName = "" }
        // The user may have moved on, or removed the host.
        guard settingsPage == .assistants, assistants.selected == nil, newAssistantHost == address,
              personalHosts.host(address) === host,
              let id = host.assistants.value?.first(where: { $0.name == name })?.id else { return }
        settingsPage = .hostedAssistant(host: address, id: id)
    }

    func removeHostedAssistant(_ editor: HostedAssistantEditor) async {
        guard let host = personalHosts.host(editor.host), await host.remove(editor) else { return }
        guard settingsPage == .hostedAssistant(host: editor.host, id: editor.id) else { return }
        assistants.select(nil)
        settingsPage = .assistants
    }

    func showAssistants(_ name: String? = nil) {
        settingsPage = .assistants
        if let name { assistants.select(name) }
    }

    @ObservationIgnored private var checkoutsTask: Task<Void, Never>?
    @ObservationIgnored private var projectThreadsTask: Task<Void, Never>?
    private var projectThreadsCache: [String: [ProjectThread]] = [:]
    @ObservationIgnored private var checkoutsCache: [String: [Checkout]] = [:]
    @ObservationIgnored private var conversationsTask: Task<Void, Never>?
    @ObservationIgnored private var reviewTask: Task<Void, Never>?
    @ObservationIgnored private var timelineTask: Task<Void, Never>?
    @ObservationIgnored private var inboxTask: Task<Void, Never>?
    @ObservationIgnored private var inboxRequestID: UUID?
    // A small session-only cache. Every visit still reads the command: another
    // client may have continued the conversation since the last listing.
    private static let recentTurnsLimit = 16
    @ObservationIgnored private var turnsPrefetch: Task<Void, Never>?
    @ObservationIgnored private var recentTurns: [(key: ComposerKey, turns: [Turn])] = []
    @ObservationIgnored private var detailTask: Task<Void, Never>?
    @ObservationIgnored private var resultOpenTask: Task<Void, Never>?
    @ObservationIgnored private var processes: [UUID: FollowUp] = [:]
    @ObservationIgnored var hostTasks: [String: Task<Void, Never>] = [:]
    /// Observations by hosted run ID; a token tells a stale one apart.
    @ObservationIgnored var observers: [String: HostedObserver] = [:]
    @ObservationIgnored let hostReconnectDelay: Duration
    @ObservationIgnored let hostReconnectAttempts: Int

    public init(
        defaults: UserDefaults = .standard,
        environment: [String: String] = ProcessInfo.processInfo.environment,
        git: URL = URL(fileURLWithPath: "/usr/bin/git"),
        hostReconnectDelay: Duration = .seconds(1),
        hostReconnectAttempts: Int = 5,
        hostCredentials: (any HostCredentialStore)? = nil
    ) {
        self.hostCredentials = hostCredentials
        self.hostReconnectDelay = hostReconnectDelay
        self.hostReconnectAttempts = hostReconnectAttempts
        self.defaults = defaults
        self.environment = environment
        self.git = git
        projects = defaults.stringArray(forKey: Self.projectsKey) ?? []
        defaultModelChoice = defaults.data(forKey: Self.modelChoiceKey).flatMap {
            try? JSONDecoder().decode(TurnModelChoice.self, from: $0)
        } ?? .init()
        assistantModelChoices = defaults.data(forKey: "assistantModelChoices").flatMap {
            try? JSONDecoder().decode([String: TurnModelChoice].self, from: $0)
        } ?? [:]
        var paths: [Binary: String] = [:]
        for binary in Binary.allCases {
            if let path = defaults.string(forKey: Self.binaryKey(binary)), !path.isEmpty { paths[binary] = path }
        }
        binaryPaths = paths
        resolveBinaries()
    }

    // MARK: Settings

    public var callosum: URL? { resolved[.callosum] }

    /// This Mac's own runs, also those its host runs in a checkout.
    var evidence: EvidenceSource? {
        callosum.map { .local(Callosum(executable: $0, checkout: selectedCheckout.map { URL(fileURLWithPath: $0.path) }
            ?? FileManager.default.homeDirectoryForCurrentUser)) }
    }

    /// Sets a binary path; what is shown is reloaded if that changes which
    /// binary is used.
    @discardableResult
    public func setBinaryPath(_ binary: Binary, _ path: String) -> Task<Void, Never> {
        // Kept as typed: trimming while the user types would eat spaces.
        let blank = path.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        binaryPaths[binary] = blank ? nil : path
        if blank {
            defaults.removeObject(forKey: Self.binaryKey(binary))
        } else {
            defaults.set(path, forKey: Self.binaryKey(binary))
        }
        let before = resolved
        resolveBinaries()
        guard resolved != before else { return Task {} }
        let agents = before[.callosum] != callosum ? agentChats.reload(executable: callosum) : nil
        let assistantList = before[.callosum] != callosum ? reloadAssistantChats() : nil
        let checkout = selectedCheckout.map { selectCheckout($0, detail: detail, savedTurns: nil) } ?? reloadProjectThreads()
        return Task {
            await agents?.value
            await assistantList?.value
            await checkout.value
        }
    }

    private func resolveBinaries() {
        let locator = BinaryLocator(configured: binaryPaths, environment: environment)
        var found: [Binary: URL] = [:]
        for binary in Binary.allCases { found[binary] = locator.locate(binary) }
        if found[.callosum] != callosum {
            projectThreadsCache.removeAll()
            resetInbox()
            detailTask?.cancel()
            recentTurns.removeAll()
            turns = .idle
        }
        resolved = found
    }

    // MARK: Projects and checkouts

    @discardableResult
    public func addProject(_ url: URL) -> Task<Void, Never> {
        // The path as chosen: standardizing would rewrite /private/var to /var.
        let path = url.path
        if !projects.contains(path) {
            projects.append(path)
            defaults.set(projects, forKey: Self.projectsKey)
        }
        return selectProject(path)
    }

    public func removeProject(_ path: String) {
        projects.removeAll { $0 == path }
        projectThreadsCache.removeValue(forKey: path)
        checkoutsCache.removeValue(forKey: path)
        defaults.set(projects, forKey: Self.projectsKey)
        if selectedProject == path { selectProject(nil) }
    }

    /// Warms the per-project checkouts and thread caches in the background so
    /// the first click on a project folder opens immediately without a loading flash.
    public func prefetchProjects() {
        let tool = callosum
        let git = git
        for path in projects where path != selectedProject {
            let projectURL = URL(fileURLWithPath: path, isDirectory: true)
            if checkoutsCache[path] == nil {
                Task.detached(priority: .utility) {
                    let list = await Checkouts.list(in: projectURL, git: git)
                    await MainActor.run { [weak self] in
                        guard let self, self.projects.contains(path), self.checkoutsCache[path] == nil else { return }
                        self.checkoutsCache[path] = list
                    }
                }
            }
            if let tool, projectThreadsCache[path] == nil {
                Task.detached(priority: .utility) {
                    guard let threads = try? await Callosum(executable: tool, checkout: projectURL).threads() else { return }
                    await MainActor.run { [weak self] in
                        guard let self, self.projects.contains(path), self.callosum == tool,
                              self.projectThreadsCache[path] == nil else { return }
                        self.projectThreadsCache[path] = threads
                    }
                }
            }
        }
    }

    /// Selects a project and opens a new composer in its directory, or the
    /// first usable checkout when that directory is not a listed checkout.
    /// Re-selecting the current project keeps the visible state intact and
    /// refreshes in the background. Cached checkouts and threads are shown
    /// immediately while fresh reads run in parallel.
    @discardableResult
    public func selectProject(_ path: String?) -> Task<Void, Never> {
        closeStandaloneChat()
        checkoutsTask?.cancel()
        projectThreadsTask?.cancel()
        guard let path else {
            projectThreads = .idle
            selectedProject = nil
            selectCheckout(nil)
            checkouts = .idle
            return Task {}
        }
        let sameProject = path == selectedProject
        let projectURL = URL(fileURLWithPath: path, isDirectory: true)
        let git = git
        // Launch both subprocess reads off MainActor immediately so they run in
        // parallel with SwiftUI's layout pass instead of waiting for it.
        let checkoutsFetch = Task.detached(priority: .userInitiated) {
            await Checkouts.list(in: projectURL, git: git)
        }
        var cachedCheckout: Checkout?
        var cachedSelectionLoad: Task<Void, Never>?
        if !sameProject {
            selectedProject = path
            if let cached = checkoutsCache[path] {
                checkouts = .loaded(cached)
                cachedCheckout = Self.defaultCheckout(for: path, in: cached)
            } else {
                checkouts = .loading
            }
            projectThreads = callosum == nil ? .idle : (projectThreadsCache[path].map { .loaded($0) } ?? .loading)
            if let checkout = cachedCheckout {
                cachedSelectionLoad = selectNewComposer(in: checkout, reloadThreads: false)
            } else {
                selectCheckout(nil)
            }
        }
        let threadsLoad = reloadProjectThreads(in: projectURL, for: path)
        let task = Task {
            let list = await withTaskCancellationHandler {
                await checkoutsFetch.value
            } onCancel: {
                checkoutsFetch.cancel()
            }
            guard !Task.isCancelled, selectedProject == path else { return }
            checkoutsCache[path] = list
            checkouts = .loaded(list)
            if selectedCheckout == nil, let checkout = Self.defaultCheckout(for: path, in: list) {
                let needsThreadReload = !Self.sameDirectory(checkout.path, path)
                await selectNewComposer(in: checkout, reloadThreads: needsThreadReload).value
                if !needsThreadReload { await threadsLoad.value }
            } else if let current = selectedCheckout,
                      !list.contains(where: { $0.path == current.path && Self.canEnter($0) }) {
                if let fallback = Self.defaultCheckout(for: path, in: list) {
                    let needsThreadReload = !Self.sameDirectory(fallback.path, path)
                    await selectNewComposer(in: fallback, reloadThreads: needsThreadReload).value
                    if !needsThreadReload { await threadsLoad.value }
                } else {
                    // A background checkout result must not close a chat opened in the meantime.
                    _ = selectCheckout(nil, detail: nil, savedTurns: nil)
                    await threadsLoad.value
                }
            } else {
                await cachedSelectionLoad?.value
                await threadsLoad.value
            }
        }
        checkoutsTask = task
        return task
    }

    private static func defaultCheckout(for project: String, in checkouts: [Checkout]) -> Checkout? {
        let usable = checkouts.filter(Self.canEnter)
        return usable.first { sameDirectory($0.path, project) } ?? usable.first
    }

    nonisolated private static func canEnter(_ checkout: Checkout) -> Bool {
        var isDirectory: ObjCBool = false
        return checkout.isUsable && FileManager.default.fileExists(atPath: checkout.path, isDirectory: &isDirectory)
            && isDirectory.boolValue
    }

    private func selectNewComposer(in checkout: Checkout, reloadThreads: Bool = true) -> Task<Void, Never> {
        let load = selectCheckout(checkout, detail: .newConversation, savedTurns: nil, reloadThreads: reloadThreads)
        if !showingAssistantChat { wantsComposerFocus = true }
        return load
    }

    /// Selects a checkout and loads its conversations and review, then shows
    /// `detail` in it.
    @discardableResult
    public func selectCheckout(_ checkout: Checkout?, detail newDetail: Detail? = nil) -> Task<Void, Never> {
        settingsPage = nil
        closeAssistantChat()
        return selectCheckout(checkout, detail: newDetail, savedTurns: nil, reloadThreads: true)
    }

    private func selectCheckout(_ checkout: Checkout?, detail newDetail: Detail?, savedTurns: [Turn]?, reloadThreads: Bool = true) -> Task<Void, Never> {
        if checkout?.path != selectedCheckout?.path {
            wantsComposerFocus = false
            conversations = .idle
            review = .idle
            timeline = .idle
            turns = .idle
            run = .idle
            fileRuns = .idle
            resetInbox()
            returnDetail = nil
        }
        selectedCheckout = checkout
        let detailLoad = selectDetail(newDetail, savedTurns: savedTurns)
        guard checkout != nil else {
            conversationsTask?.cancel()
            reviewTask?.cancel()
            timelineTask?.cancel()
            return Task {}
        }
        let conversationsLoad = reloadConversations(reloadThreads: reloadThreads)
        let reviewLoad = reloadReview()
        let hostLoad = refreshHost()
        let timelineLoad = reloadTimeline()
        let inboxLoad = isInboxVisible ? reloadInbox() : nil
        return Task {
            await conversationsLoad.value
            await reviewLoad.value
            await timelineLoad.value
            await inboxLoad?.value
            await detailLoad.value
            await hostLoad.value
        }
    }

    /// Lists the checkouts again and reloads what is shown, keeping the
    /// selection where it still exists.
    @discardableResult
    public func refresh() -> Task<Void, Never> {
        resolveBinaries()
        let agents = agentChats.reload(executable: callosum)
        let assistantList = reloadAssistantChats()
        guard let project = selectedProject else {
            return Task { await agents.value; await assistantList.value }
        }
        checkoutsTask?.cancel()
        let checkoutPath = selectedCheckout?.path
        let git = git
        let task = Task {
            let list = await Checkouts.list(in: URL(fileURLWithPath: project, isDirectory: true), git: git)
            guard !Task.isCancelled, selectedProject == project else { return }
            checkouts = .loaded(list)
            guard selectedCheckout?.path == checkoutPath else {
                await reloadProjectThreads().value
                return
            }
            if let same = list.first(where: { $0.path == checkoutPath && Self.canEnter($0) }) {
                await selectCheckout(same, detail: detail, savedTurns: nil).value
            } else if let fallback = Self.defaultCheckout(for: project, in: list) {
                await selectNewComposer(in: fallback).value
            } else {
                _ = selectCheckout(nil, detail: nil, savedTurns: nil)
                await reloadProjectThreads().value
            }
        }
        checkoutsTask = task
        return Task {
            await agents.value
            await assistantList.value
            await task.value
        }
    }

    // MARK: New workspace

    /// Whether a second checkout of the selected one can be created now.
    public var canCreateWorkspace: Bool {
        selectedCheckout != nil && callosum != nil && workspaceCreation != .loading
    }

    /// Asks the command for a second, clean checkout of the selected one's
    /// `HEAD`, for work in parallel with it. Once created, the checkouts are
    /// listed again and, if the user still has the source selected, the new
    /// checkout is selected with a new conversation, so a second assignment
    /// can start there. A failure is shown and changes nothing. The returned
    /// task ends when that is done; nil if nothing was started.
    @discardableResult
    public func createWorkspace() -> Task<Void, Never>? {
        guard canCreateWorkspace, let source = selectedCheckout, let tool = callosum else { return nil }
        let project = selectedProject
        let sourceDetail = detail
        workspaceCreation = .loading
        let git = git
        return Task {
            let created: CreatedWorkspace
            do {
                created = try await Callosum(executable: tool, checkout: source.url).createWorkspace()
            } catch {
                workspaceCreation = .failed(error.localizedDescription)
                return
            }
            workspaceCreation = .loaded(created)
            guard selectedProject == project else { return }
            let list = await Checkouts.list(in: URL(fileURLWithPath: project ?? source.path, isDirectory: true), git: git)
            guard selectedProject == project else { return }
            checkouts = .loaded(list)
            // Navigate only if the user did not move on meanwhile.
            guard selectedCheckout?.path == source.path, detail == sourceDetail,
                  let linked = list.first(where: { Self.sameDirectory($0.path, created.path) && Self.canEnter($0) }) else { return }
            await selectNewComposer(in: linked).value
        }
    }

    /// Clears a finished creation's result, such as a shown refusal.
    public func dismissWorkspaceCreation() {
        if workspaceCreation != .loading { workspaceCreation = .idle }
    }

    private static func sameDirectory(_ a: String, _ b: String) -> Bool {
        a == b || URL(fileURLWithPath: a).resolvingSymlinksInPath().path == URL(fileURLWithPath: b).resolvingSymlinksInPath().path
    }

    // MARK: Saved work

    func reloadProjectThreads(in directory: URL? = nil, for targetProject: String? = nil) -> Task<Void, Never> {
        projectThreadsTask?.cancel()
        guard let project = targetProject ?? selectedProject, let tool = callosum,
              let checkoutURL = directory ?? Self.defaultCheckout(for: project, in: checkouts.value ?? [])?.url else {
            projectThreads = .idle
            return Task {}
        }
        if projectThreads.value == nil {
            projectThreads = projectThreadsCache[project].map { .loaded($0) } ?? .loading
        }
        let task = load({ try await Callosum(executable: tool, checkout: checkoutURL).threads() },
                        isCurrent: { [weak self] in self?.selectedProject == project && self?.callosum == tool },
                        apply: { [weak self] state in
                            guard let self else { return }
                            if let threads = state.value { self.projectThreadsCache[project] = threads }
                            self.projectThreads = state
                        })
        projectThreadsTask = task
        return task
    }

    /// Updates both saved-work lists, including after local or hosted sends.
    @discardableResult
    public func reloadConversations() -> Task<Void, Never> {
        reloadConversations(reloadThreads: true)
    }

    private func reloadConversations(reloadThreads: Bool) -> Task<Void, Never> {
        let threadsLoad = reloadThreads ? reloadProjectThreads() : nil
        conversationsTask?.cancel()
        guard let checkout = selectedCheckout, let tool = callosum else {
            conversations = .idle
            return threadsLoad ?? Task {}
        }
        if conversations.value == nil { conversations = .loading }
        let task = load({ try await Callosum(executable: tool, checkout: checkout.url).conversations() },
                        isCurrent: { [weak self] in self?.selectedCheckout?.path == checkout.path },
                        apply: { [weak self] in self?.conversations = $0 })
        conversationsTask = task
        return Task {
            await task.value
            await threadsLoad?.value
        }
    }

    @discardableResult
    public func reloadReview() -> Task<Void, Never> {
        reviewTask?.cancel()
        guard let checkout = selectedCheckout else {
            review = .idle
            return Task {}
        }
        if review.value == nil { review = .loading }
        let helper = resolved[.review]
        let task = load({ await Review.load(helper: helper, checkout: checkout.url) },
                        isCurrent: { [weak self] in self?.selectedCheckout?.path == checkout.path },
                        apply: { [weak self] in self?.review = $0 })
        reviewTask = task
        return task
    }

    @discardableResult
    public func reloadTimeline() -> Task<Void, Never> {
        timelineTask?.cancel()
        guard let checkout = selectedCheckout, let tool = callosum else {
            timeline = .idle
            return Task {}
        }
        if timeline.value == nil { timeline = .loading }
        let task = load({ try await Callosum(executable: tool, checkout: checkout.url).timeline() },
                        isCurrent: { [weak self] in self?.selectedCheckout?.path == checkout.path },
                        apply: { [weak self] in self?.timeline = $0 })
        timelineTask = task
        return task
    }

    /// Reads the inbox for the selected checkout, without changing the open conversation.
    @discardableResult
    public func reloadInbox() -> Task<Void, Never> {
        let previous = inbox == .loading ? .idle : inbox
        resetInbox()
        guard let checkout = selectedCheckout, let tool = callosum else { return Task {} }
        inbox = .loading
        let requestID = UUID()
        inboxRequestID = requestID
        let task = Task {
            let state: Loadable<[InboxItem]>
            do {
                state = .loaded(try await Callosum(executable: tool, checkout: checkout.url).inbox())
            } catch {
                state = .failed(error.localizedDescription)
            }
            // A superseded refresh must not restore rows from an old checkout.
            guard inboxRequestID == requestID else { return }
            inboxRequestID = nil
            inboxTask = nil
            inbox = Task.isCancelled ? previous : state
        }
        inboxTask = task
        return task
    }

    private func updateInboxVisibility(wasVisible: Bool) {
        guard wasVisible != isInboxVisible else { return }
        if isInboxVisible { reloadInbox() } else { resetInbox() }
    }

    private func resetInbox() {
        inboxTask?.cancel()
        inboxTask = nil
        inboxRequestID = nil
        inbox = .idle
        hideInboxDecision()
        cancelResultOpen(from: .inbox)
    }

    /// The run IDs known for the selected checkout, newest first.
    public var activity: [String] {
        selectedCheckout.flatMap { knownRuns[$0.path] } ?? []
    }

    /// Adds a run ID the user entered to the selected checkout's activity.
    public func addRun(_ id: String) {
        guard let checkout = selectedCheckout else { return }
        addRun(id, checkout: checkout.path)
    }

    func addRun(_ id: String, checkout: String) {
        let id = id.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !id.isEmpty else { return }
        var runs = knownRuns[checkout] ?? []
        runs.removeAll { $0 == id }
        runs.insert(id, at: 0)
        knownRuns[checkout] = runs
    }

    private struct InboxDecision {
        let id = UUID()
        let item: InboxItem
        var state: Loadable<DecisionBrief?> = .loading
    }

    private var shownInboxDecision: InboxDecision?
    @ObservationIgnored private var inboxDecisionTask: Task<Void, Never>?

    public func canShowInboxDecision(_ item: InboxItem) -> Bool {
        inboxResultUnavailable(item) == nil && !item.live && item.outcome == "completed" && callosum != nil
    }

    public func inboxDecision(for item: InboxItem) -> Loadable<DecisionBrief?> {
        guard shownInboxDecision?.item == item else { return .idle }
        return shownInboxDecision?.state ?? .idle
    }

    /// Expands one inbox row by reading only the linked saved decision.
    @discardableResult
    public func showInboxDecision(_ item: InboxItem) -> Task<Void, Never> {
        guard canShowInboxDecision(item),
              let checkout = selectedCheckout, let tool = callosum else { return Task {} }
        hideInboxDecision()
        let request = InboxDecision(item: item)
        shownInboxDecision = request
        let task = Task {
            let state: Loadable<DecisionBrief?>
            do {
                let brief = try await Callosum(executable: tool, checkout: checkout.url)
                    .decision(runID: item.runID, conversationID: item.conversationID)
                state = .loaded(brief)
            } catch {
                state = .failed(error.localizedDescription)
            }
            guard shownInboxDecision?.id == request.id else { return }
            inboxDecisionTask = nil
            if Task.isCancelled {
                shownInboxDecision = nil
            } else {
                shownInboxDecision?.state = state
            }
        }
        inboxDecisionTask = task
        return task
    }

    public func hideInboxDecision() {
        inboxDecisionTask?.cancel()
        inboxDecisionTask = nil
        shownInboxDecision = nil
    }

    // MARK: Assistant results

    private enum ResultSource { case inbox, assistants }
    private var resultSource: ResultSource?
    private var resultError: String?
    private var isOpeningResult = false

    public var inboxResultError: String? { resultSource == .inbox ? resultError : nil }
    public var isOpeningInboxResult: Bool { resultSource == .inbox && isOpeningResult }
    public var assistantResultError: String? { resultSource == .assistants ? resultError : nil }
    public var isOpeningAssistantResult: Bool { resultSource == .assistants && isOpeningResult }

    public func inboxResultUnavailable(_ item: InboxItem) -> String? {
        guard inbox.value?.contains(item) == true else { return "This result is no longer in the checkout’s inbox." }
        return Self.unlinkedResult(run: item.runID, conversation: item.conversationID, outcome: item.outcome)
    }

    /// Opens only a result from the current checkout's loaded inbox.
    @discardableResult
    public func openInboxResult(_ item: InboxItem) -> Task<Void, Never> {
        guard inboxResultUnavailable(item) == nil, let checkout = selectedCheckout else { return Task {} }
        return openSavedAssistantResult(conversation: item.conversationID, run: item.runID, checkout: checkout, from: .inbox)
    }

    private static func unlinkedResult(run: String, conversation: String, outcome: String) -> String? {
        if run.isEmpty || outcome == "not_accepted" { return "No run was accepted." }
        if conversation.isEmpty { return "No saved conversation is linked to this run." }
        return nil
    }

    public func assistantResultUnavailable(_ work: AssistantWork, in responsibility: Responsibility) -> String? {
        if let reason = Self.unlinkedResult(run: work.runID, conversation: work.conversationID, outcome: work.outcome) { return reason }
        if callosum == nil { return "Set the callosum command path to open this conversation." }
        if checkout(for: responsibility) == nil { return "Select the responsibility’s checkout to open its saved conversation." }
        return nil
    }

    private func checkout(for responsibility: Responsibility) -> Checkout? {
        let match: (Checkout) -> Bool = { checkout in
            checkout.isUsable && Self.sameDirectory(checkout.path, responsibility.workspace)
        }
        if let selectedCheckout, match(selectedCheckout) { return selectedCheckout }
        return checkouts.value?.first(where: match)
    }

    /// Reads the linked conversation, then opens it in the responsibility's checkout.
    @discardableResult
    public func openAssistantResult(_ work: AssistantWork, in responsibility: Responsibility) -> Task<Void, Never> {
        if let reason = assistantResultUnavailable(work, in: responsibility) {
            cancelResultOpen()
            resultSource = .assistants
            resultError = reason
            return Task {}
        }
        guard let checkout = checkout(for: responsibility) else { return Task {} }
        return openSavedAssistantResult(conversation: work.conversationID, run: work.runID, checkout: checkout, from: .assistants)
    }

    private func openSavedAssistantResult(
        conversation: String, run: String, checkout: Checkout, from source: ResultSource
    ) -> Task<Void, Never> {
        cancelResultOpen()
        guard let executable = callosum else { return Task {} }
        let command = Callosum(executable: executable, checkout: checkout.url)
        let assistant = source == .assistants ? assistants.selected : nil
        let originalCheckout = selectedCheckout?.path
        resultSource = source
        isOpeningResult = true
        let task = Task {
            let loaded: Result<[Turn], Error>
            do {
                loaded = .success(try await command.assistantResultTurns(conversation: conversation, run: run))
            } catch {
                loaded = .failure(error)
            }
            guard !Task.isCancelled else { return }
            resultOpenTask = nil
            isOpeningResult = false
            guard selectedCheckout?.path == originalCheckout, callosum == executable else { return }
            if source == .assistants {
                guard settingsPage == .assistants, assistants.selected == assistant else { return }
            }
            switch loaded {
            case .success(let savedTurns):
                if source == .assistants {
                    settingsPage = nil
                    closeAssistantChat()
                }
                let result = Detail.conversation(conversation)
                if selectedCheckout?.path == checkout.path {
                    await selectDetail(result, savedTurns: savedTurns).value
                } else {
                    await selectCheckout(checkout, detail: result, savedTurns: savedTurns).value
                }
            case .failure(let error):
                resultError = "Saved conversation unavailable: \(error.localizedDescription)"
            }
        }
        resultOpenTask = task
        return task
    }

    func cancelAssistantResultOpen() { cancelResultOpen(from: .assistants) }

    private func cancelResultOpen(from source: ResultSource? = nil) {
        guard source == nil || source == resultSource else { return }
        resultOpenTask?.cancel()
        resultOpenTask = nil
        isOpeningResult = false
        resultSource = nil
        resultError = nil
    }

    // MARK: Detail

    @discardableResult
    public func selectDetail(_ newDetail: Detail?) -> Task<Void, Never> {
        settingsPage = nil
        closeAssistantChat()
        return selectDetail(newDetail, savedTurns: nil)
    }

    private func selectDetail(_ newDetail: Detail?, savedTurns: [Turn]?) -> Task<Void, Never> {
        cancelResultOpen()
        switch newDetail {
        case .conversation, .newConversation: returnDetail = newDetail
        case nil: returnDetail = nil
        case .run, .file: break
        }
        if newDetail != detail {
            wantsComposerFocus = false
            turns = .idle
            run = .idle
            fileRuns = .idle
        }
        detail = newDetail
        // Seed the checkout's new-conversation composer once. Never apply
        // remembered defaults to an existing conversation implicitly.
        if let key = composerKey, composerTarget == .some(nil), composerModelChoices[key] == nil {
            composerModelChoices[key] = defaultModelChoice
        }
        if case .conversation(let id) = newDetail, let savedTurns {
            detailTask?.cancel()
            setTurns(.loaded(savedTurns), for: id)
            return Task {}
        }
        return reloadDetail()
    }

    /// Opens a run in Activity, adding it to the known runs.
    @discardableResult
    public func openRun(_ id: String) -> Task<Void, Never> {
        addRun(id)
        inspectorTab = .activity
        return selectDetail(.run(id))
    }

    @discardableResult
    public func openConversation(_ id: String) -> Task<Void, Never> {
        selectDetail(.conversation(id))
    }

    /// Opens the composer for a new conversation in the selected checkout.
    @discardableResult
    public func newConversation() -> Task<Void, Never> {
        guard selectedCheckout != nil else { return Task {} }
        if detail == .newConversation, let id = foregroundChatID,
           let chat = foregroundChats[id], chat.session.conversationID != nil, !chat.awaitingWorktree {
            foregroundChats[id]?.showsInOrigin = false
        }
        let load = selectDetail(.newConversation)
        wantsComposerFocus = true
        return load
    }

    /// Whether a file or run is shown that was opened from a conversation.
    public var canReturnToConversation: Bool {
        guard !showingAssistantChat else { return false }
        return switch detail {
        case .file, .run: returnDetail != nil
        default: false
        }
    }

    /// Goes back from a file or run to the conversation it was opened from,
    /// with its draft.
    @discardableResult
    public func returnToConversation() -> Task<Void, Never> {
        guard canReturnToConversation, let target = returnDetail else { return Task {} }
        return selectDetail(target)
    }

    /// The selected checkout's conversations, newest first, grouped by day
    /// as the sidebar shows them.
    public var recentGroups: [RecentGroup] {
        RecentGroup.group(conversations.value ?? [], now: .now, calendar: .current)
    }

    /// Opens a listed thread in its original checkout, never in the current
    /// checkout as a fallback. A stale or unavailable thread is left alone.
    @discardableResult
    public func openThread(_ thread: ProjectThread) -> Task<Void, Never> {
        settingsPage = nil
        guard projectThreads.value?.contains(where: { $0.id == thread.id && $0.workspace == thread.workspace }) == true else { return Task {} }
        if let checkout = checkout(for: thread) {
            if selectedCheckout?.path == checkout.path { return openConversation(thread.id) }
            return selectCheckout(checkout, detail: .conversation(thread.id))
        }
        guard let project = selectedProject else { return Task {} }
        let source = URL(fileURLWithPath: project, isDirectory: true)
        let selection = composerKey
        let priorDetail = detail
        return Task {
            let list = await Checkouts.list(in: source, git: git)
            guard selectedProject == project, composerKey == selection, detail == priorDetail,
                  !showingAssistantChat, !showingSettings,
                  let checkout = list.first(where: { Self.sameDirectory($0.path, thread.workspace) && Self.canEnter($0) }) else { return }
            checkouts = .loaded(list)
            checkoutsCache[project] = list
            await selectCheckout(checkout, detail: .conversation(thread.id)).value
        }
    }

    /// A saved thread with the project it was listed under.
    struct RecentThread: Identifiable, Equatable {
        let project: String
        let thread: ProjectThread
        var id: String { thread.id }
    }

    func threads(of project: String) -> [ProjectThread] { projectThreadsCache[project] ?? [] }

    /// The newest threads across all projects, as far as they have been loaded.
    /// Two projects can be checkouts of one repository and list the same threads.
    func recentThreads(limit: Int) -> [RecentThread] {
        var seen: Set<String> = []
        return projects
            .flatMap { project in (projectThreadsCache[project] ?? []).map { RecentThread(project: project, thread: $0) } }
            .filter { seen.insert($0.id).inserted }
            .sorted { $0.thread.updated > $1.thread.updated }
            .prefix(limit).map(\.self)
    }

    /// Selects the thread's project and opens the thread in its checkout. If that
    /// checkout is gone, the project stays open on a new conversation.
    @discardableResult
    func openRecentThread(_ recent: RecentThread) -> Task<Void, Never> {
        let project = selectProject(recent.project)
        if checkouts.value != nil { return openThread(recent.thread) }
        return Task {
            await project.value
            // The user may have moved on while the checkouts loaded.
            guard selectedProject == recent.project, detail == .newConversation,
                  !showingAssistantChat, !showingSettings else { return }
            await openThread(recent.thread).value
        }
    }

    private func checkout(for thread: ProjectThread) -> Checkout? {
        checkouts.value?.first { Self.sameDirectory($0.path, thread.workspace) && Self.canEnter($0) }
    }

    /// Steps through the project’s openable top-level threads in newest-first
    /// order, stopping at either end. From a composer or non-thread detail,
    /// opens the newest thread.
    @discardableResult
    public func openAdjacentConversation(_ offset: Int) -> Task<Void, Never> {
        let threads = (projectThreads.value ?? []).compactMap { thread in
            checkout(for: thread).map { (thread: thread, checkout: $0) }
        }
        guard let first = threads.first else { return Task {} }
        guard !showingAssistantChat, let current = threads.firstIndex(where: {
            detail == .conversation($0.thread.id) && selectedCheckout?.path == $0.checkout.path
        }) else { return openThread(first.thread) }
        let step = min(max(offset, -current), threads.count - 1 - current)
        guard step != 0 else { return Task {} }
        return openThread(threads[current + step].thread)
    }

    /// Whether the composer of `conversation` (nil: a new one) in the
    /// selected checkout has unsent text.
    public func hasDraft(_ conversation: String?) -> Bool {
        guard let checkout = selectedCheckout else { return false }
        return drafts[ComposerKey(checkout: checkout.path, conversation: conversation)] != nil
    }

    /// The saved thread title, or the prompt seen when opening other work.
    public func title(of conversation: String) -> String {
        projectThreads.value?.first { $0.id == conversation }?.title ?? titles[conversation] ?? conversation
    }

    var detailTitle: String {
        switch detail {
        case nil: return "Callosum"
        case .newConversation: return "New Conversation"
        case .run(let id): return id
        case .file(let path): return (path as NSString).lastPathComponent
        case .conversation(let id):
            let title = title(of: id)
            return title == id ? "Conversation" : title
        }
    }

    var detailSubtitle: String {
        switch detail {
        case .conversation, .newConversation:
            selectedCheckout.map { ($0.path as NSString).abbreviatingWithTildeInPath } ?? ""
        default: ""
        }
    }

    /// The selected changed file, from the loaded review.
    public var selectedFile: ReviewFile? {
        guard case .file(let path) = detail, case .loaded(.ready(let snapshot)) = review else { return nil }
        return snapshot.files.first { $0.path == path }
    }

    @discardableResult
    func reloadDetail() -> Task<Void, Never> {
        detailTask?.cancel()
        guard let shown = detail, let checkout = selectedCheckout, let tool = callosum else { return Task {} }
        let callosum = Callosum(executable: tool, checkout: checkout.url)
        let isCurrent: @MainActor () -> Bool = { [weak self] in
            self?.detail == shown && self?.selectedCheckout?.path == checkout.path
        }
        let task: Task<Void, Never>
        switch shown {
        case .conversation(let id):
            if turns.value == nil {
                let key = ComposerKey(checkout: checkout.path, conversation: id)
                if let cached = recentTurns.first(where: { $0.key == key }) {
                    turns = .loaded(cached.turns)
                } else {
                    turns = .loading
                }
            }
            task = load({ try await callosum.turns(of: id) }, isCurrent: isCurrent) { [weak self] result in
                self?.setTurns(result, for: id)
            }
        case .run(let id):
            if run.value == nil { run = .loading }
            task = load({ try await callosum.run(id) }, isCurrent: isCurrent, apply: { [weak self] in self?.run = $0 })
        case .file(let path):
            if fileRuns.value == nil { fileRuns = .loading }
            task = load({ try await callosum.runsChanging(path) }, isCurrent: isCurrent) { [weak self] result in
                self?.fileRuns = result
                for entry in result.value?.reversed() ?? [] { self?.addRun(entry.runID, checkout: checkout.path) }
            }
        case .newConversation:
            return Task {}
        }
        detailTask = task
        return task
    }

    private func setTurns(_ loaded: Loadable<[Turn]>, for id: String) {
        guard let checkout = selectedCheckout else { return }
        let key = ComposerKey(checkout: checkout.path, conversation: id)
        invalidateTurns(key)
        if let saved = loaded.value {
            recentTurns.insert((key, saved), at: 0)
            if recentTurns.count > Self.recentTurnsLimit { recentTurns.removeLast() }
        }
        // Revalidation shouldn't cause a second transcript render on a hit.
        guard turns != loaded else { return }
        turns = loaded
        if let prompt = loaded.value?.first?.prompt { remember(prompt, as: id) }
    }

    /// Reads the newest listed conversations one at a time, so a first click
    /// usually shows its transcript without waiting for the command.
    @discardableResult
    public func prefetchTurns() -> Task<Void, Never> {
        turnsPrefetch?.cancel()
        guard let tool = callosum, let project = selectedProject, let threads = projectThreads.value else { return Task {} }
        let task = Task(priority: .utility) {
            for thread in threads.prefix(8) {
                guard let checkout = checkout(for: thread) else { continue }
                let key = ComposerKey(checkout: checkout.path, conversation: thread.id)
                if recentTurns.contains(where: { $0.key == key }) { continue }
                let saved = try? await Callosum(executable: tool, checkout: checkout.url).turns(of: thread.id)
                guard !Task.isCancelled, selectedProject == project, callosum == tool else { return }
                if let saved, recentTurns.count < Self.recentTurnsLimit, !recentTurns.contains(where: { $0.key == key }) {
                    recentTurns.append((key, saved))
                }
            }
        }
        turnsPrefetch = task
        return task
    }

    func invalidateTurns(_ key: ComposerKey) {
        recentTurns.removeAll { $0.key == key }
    }

    /// Runs `work` off MainActor so subprocesses start immediately without
    /// waiting for SwiftUI layout, and applies its result on MainActor only if
    /// the selection it was started for is still current.
    private func load<Value: Sendable>(
        _ work: @escaping @Sendable () async throws -> Value,
        isCurrent: @escaping @MainActor () -> Bool,
        apply: @escaping @MainActor (Loadable<Value>) -> Void
    ) -> Task<Void, Never> {
        Task.detached(priority: .userInitiated) {
            let result: Loadable<Value>
            do {
                result = .loaded(try await work())
            } catch is CancellationError {
                return
            } catch {
                result = .failed(error.localizedDescription)
            }
            await MainActor.run {
                guard !Task.isCancelled, isCurrent() else { return }
                apply(result)
            }
        }
    }

    // MARK: Follow-up

    /// The conversation the composer continues; nil for a new one. Not
    /// meaningful unless `composerTarget` is set.
    var composerTarget: String?? {
        switch detail {
        case .conversation(let id): id
        case .newConversation: .some(nil)
        default: nil
        }
    }

    /// The selected composer's draft key, if a composer is shown.
    var composerKey: ComposerKey? {
        guard let checkout = selectedCheckout, let target = composerTarget else { return nil }
        return ComposerKey(checkout: checkout.path, conversation: target)
    }

    /// The shown composer's unsent text; empty when no composer is shown.
    public var draft: String {
        get { composerKey.flatMap { drafts[$0] } ?? "" }
        set {
            guard let key = composerKey else { return }
            drafts[key] = newValue.isEmpty ? nil : newValue
        }
    }

    /// Files to send with the shown composer's text.
    var attachments: [URL] {
        get { composerKey.flatMap { draftAttachments[$0] } ?? [] }
        set {
            guard let key = composerKey else { return }
            draftAttachments[key] = newValue.isEmpty ? nil : newValue
        }
    }

    /// Empties a composer whose message was taken.
    func clearDraft(_ key: ComposerKey) {
        drafts[key] = nil
        draftAttachments[key] = nil
    }

    /// Returns a refused message to its composer, unless something was written there since.
    func restoreDraft(_ text: String, _ files: [URL], to key: ComposerKey) {
        guard drafts[key] == nil, draftAttachments[key] == nil else { return }
        drafts[key] = text
        draftAttachments[key] = files.isEmpty ? nil : files
    }

    var composerSkills: ComposerSkills? {
        guard let tool = callosum, let checkout = selectedCheckout, checkout.isUsable else { return nil }
        return ComposerSkills(executable: tool, workspace: checkout.url)
    }

    /// The shown composer's overrides, independent of other open drafts.
    public var composerModelChoice: TurnModelChoice {
        get { composerKey.flatMap { composerModelChoices[$0] } ?? .init() }
        set {
            guard let key = composerKey else { return }
            composerModelChoices[key] = newValue
        }
    }

    /// Only the open model picker requests discovery. Never fall back to a
    /// different runtime on a hosted failure.
    public func discoverModels() async throws -> ModelCatalog {
        guard let tool = callosum, let checkout = selectedCheckout, checkout.isUsable else {
            throw CommandError.invalidRequest("Choose a usable checkout and configure callosum first.")
        }
        return try await ModelCatalog.load(executable: tool, checkout: checkout.url, hosted: runMode == .hosted)
    }

    /// A selected host owns its usage; local limits are not scoped to a checkout.
    var sidebarUsageRoute: SidebarUsage.Route? {
        guard let tool = callosum else { return nil }
        if let checkout = selectedCheckout, checkout.isUsable, runMode == .hosted {
            return .init(executable: tool, checkout: checkout.url, hosted: true)
        }
        // Read only user and environment settings, not a project's model configuration.
        return .init(executable: tool, checkout: URL(fileURLWithPath: "/var/empty", isDirectory: true), hosted: false)
    }

    /// Remembers only the three model fields, for future new composers.
    public func rememberComposerModelChoice() {
        guard composerKey != nil else { return }
        defaultModelChoice = composerModelChoice.trimmed
        defaults.set(try? JSONEncoder().encode(defaultModelChoice), forKey: Self.modelChoiceKey)
    }

    var canFocusComposer: Bool {
        !showingSettings && (showingAssistantChat || (selectedCheckout != nil && (composerTarget != nil || canReturnToConversation)))
    }

    /// Returns to the composer if needed and asks it to take keyboard focus.
    @discardableResult
    public func focusComposer() -> Task<Void, Never> {
        guard canFocusComposer else { return Task {} }
        let load = canReturnToConversation ? returnToConversation() : Task {}
        wantsComposerFocus = true
        return load
    }

    func remember(_ prompt: String, as conversation: String) {
        let line = prompt.split(maxSplits: 1, whereSeparator: \.isNewline).first.map(String.init) ?? ""
        let title = line.trimmingCharacters(in: .whitespaces)
        if !title.isEmpty { titles[conversation] = String(title.prefix(120)) }
    }

    /// Whether the composer can ask to send its text: a follow-up in a
    /// conversation, or the first message of a new one.
    /// In hosted mode, a conversation with an active hosted run takes
    /// steering instead (`steerHostedRun`).
    public var canRequestFollowUp: Bool {
        guard composerTarget != nil, selectedCheckout != nil, callosum != nil else { return false }
        guard SkillCommand(draft: draft).message != nil else { return false }
        guard let key = composerKey, let checkout = selectedCheckout, Self.canEnter(checkout) else { return false }
        guard followUp?.isRunning != true else { return false }
        let options = key.conversation == nil ? composerStartOptions : .init()
        guard options.isValid else { return false }
        let localBusy = foregroundChats.values.contains { chat in
            chat.session.isRunning && (chat.awaitingWorktree
                ? Self.sameDirectory(chat.origin.checkout, key.checkout)
                : Self.sameDirectory(chat.session.checkout, key.checkout))
        }
        let hostBusy = hostedRuns.contains { run in
            (run.isActive || run.phase == .sending) && Self.sameDirectory(run.checkout, key.checkout)
        }
        // Provisioning an isolated checkout does not take the source checkout's writer.
        guard options.worktree || !(localBusy || hostBusy) else { return false }
        if let run = composerHostedRun {
            if run.isActive || run.phase == .sending { return false }
            if case .uncertain = run.phase { return false }
        }
        return true
    }

    /// Snapshot the draft and its destination before starting any asynchronous work.
    @discardableResult
    public func requestFollowUp() -> Task<Void, Never>? {
        guard canRequestFollowUp, let key = composerKey, let tool = callosum,
              let message = SkillCommand(draft: draft).message else { return nil }
        let request = ComposerMessage(conversationID: key.conversation, checkout: key.checkout, draft: draft,
                                      message: message, attachments: attachments, modelChoice: composerModelChoice.trimmed)
        let options = key.conversation == nil ? composerStartOptions : .init()
        if runMode == .hosted, options.isDefault { return startHosted(request) }
        // Keep a skill command editable until the runtime admits it.
        if request.message.skill == nil { clearDraft(key) }
        if let previous = foregroundChatID { foregroundChats[previous] = nil }
        // Saved history owns old replies; retain only a small number of settled live overlays.
        let settled = foregroundChats.filter { !$0.value.session.isRunning && processes[$0.key] == nil }
        for (old, _) in settled.sorted(by: { $0.value.order > $1.value.order }).dropFirst(Self.recentTurnsLimit - 1) {
            foregroundChats[old] = nil
        }
        let id = UUID()
        foregroundOrder += 1
        foregroundChats[id] = ForegroundChat(origin: key, order: foregroundOrder,
            session: FollowUpSession(conversationID: key.conversation, isStart: key.conversation == nil,
                                     checkout: key.checkout, text: request.text, attachments: request.attachments),
            awaitingWorktree: options.worktree)
        let command = Callosum(executable: tool, checkout: URL(fileURLWithPath: key.checkout, isDirectory: true))
        let started: FollowUp
        do {
            if let conversation = key.conversation {
                started = try command.followUp(conversation, text: request.text, modelChoice: request.modelChoice,
                                               skill: request.message.skill, attachments: request.attachments)
            } else {
                started = try command.start(text: request.text, modelChoice: request.modelChoice, skill: request.message.skill,
                                            attachments: request.attachments, options: options)
            }
        } catch {
            foregroundChats[id]?.session.launchError = error.localizedDescription
            if request.message.skill == nil { restoreDraft(request.draft, request.attachments, to: key) }
            return nil
        }
        processes[id] = started
        let project = selectedProject
        return Task {
            for await event in started.events {
                if case .progress(let progress) = event, progress.kind == .accepted,
                   request.message.skill != nil, drafts[key] == request.draft {
                    clearDraft(key)
                }
                receive(event, in: id, project: project, options: options)
            }
            await finish(id, request: request, project: project)
        }
    }

    /// Interrupts only the reply in the shown composer.
    public func stopFollowUp() {
        if let id = foregroundChatID { stopFollowUp(id) }
    }

    private func foregroundRun(for thread: ProjectThread) -> UUID? {
        foregroundChats.first { _, chat in
            chat.session.conversationID == thread.id && chat.session.isRunning && !chat.session.stopRequested &&
                !chat.awaitingWorktree && Self.sameDirectory(chat.session.checkout, thread.workspace)
        }?.key
    }

    private func stoppableHostedRun(for thread: ProjectThread) -> HostedRun? {
        hostedRuns.last {
            $0.conversationID == thread.id && $0.canStop && !$0.stopRequested && Self.sameDirectory($0.checkout, thread.workspace)
        }
    }

    func canStopReply(in thread: ProjectThread) -> Bool {
        foregroundRun(for: thread) != nil || stoppableHostedRun(for: thread) != nil
    }

    func stopReply(in thread: ProjectThread) {
        if let id = foregroundRun(for: thread) { stopFollowUp(id) }
        else if let run = stoppableHostedRun(for: thread) { stopHostedRun(run.id) }
    }

    private func stopFollowUp(_ id: UUID) {
        guard foregroundChats[id]?.session.isRunning == true, let process = processes[id] else { return }
        foregroundChats[id]?.session.stopRequested = true
        process.stop()
    }

    public func dismissFollowUp() {
        if let id = foregroundChatID, foregroundChats[id]?.session.isRunning == false { foregroundChats[id] = nil }
    }

    private func receive(_ event: FollowUpEvent, in id: UUID, project: String?, options: ConversationStartOptions) {
        guard var chat = foregroundChats[id] else { return }
        var session = chat.session
        switch event {
        case .answer(let chunk): session.answer += chunk
        case .progress(let progress):
            session.record(progress)
            if session.runID == nil { session.runID = progress.runID }
            if progress.kind == .accepted, session.isStart, session.conversationID == nil {
                session.conversationID = progress.fields["conversation"]
                if chat.awaitingWorktree, let path = progress.checkout {
                    session.checkout = path
                    chat.awaitingWorktree = false
                }
                if let conversation = session.conversationID, !chat.awaitingWorktree {
                    remember(options.name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? session.text : options.name,
                             as: conversation)
                    startOptions[chat.origin] = nil
                }
            }
            if progress.kind == .state { session.state = progress.fields["state"] }
        case .activity(let activity): session.record(activity)
        case .stderr(let line): session.lines.append(.verbatim(line))
        case .exit(let status):
            session.work.finish()
            session.exitStatus = status
            if chat.awaitingWorktree, session.conversationID != nil {
                session.launchError = "Callosum didn’t report the new worktree. Open the saved chat from its project to continue."
            }
        }
        let placed = foregroundChats[id]?.awaitingWorktree == true && !chat.awaitingWorktree
        chat.session = session
        foregroundChats[id] = chat
        if placed, let conversation = session.conversationID, selectedProject == project, composerKey == chat.origin,
           !showingAssistantChat, !showingSettings {
            let checkout = Checkout(path: session.checkout)
            guard Self.canEnter(checkout) else { return }
            foregroundChats[id]?.showsInOrigin = false
            moveDraft(from: chat.origin, to: ComposerKey(checkout: checkout.path, conversation: conversation))
            _ = selectCheckout(checkout, detail: .conversation(conversation))
        }
    }

    var composerSteersForeground: Bool {
        guard let id = foregroundChatID, let chat = foregroundChats[id] else { return false }
        return chat.session.isRunning && !chat.session.stopRequested && chat.session.runID != nil &&
            !chat.awaitingWorktree && !chat.session.sendingSteering && attachments.isEmpty
    }

    @discardableResult
    func steerForeground() -> Task<Void, Never>? {
        guard composerSteersForeground, let id = foregroundChatID, let chat = foregroundChats[id],
              let run = chat.session.runID, let tool = callosum, let key = composerKey,
              let text = SkillCommand(draft: draft).steeringText else { return nil }
        let original = draft
        clearDraft(key)
        foregroundChats[id]?.session.sendingSteering = true
        foregroundChats[id]?.session.steeringError = nil
        let command = Callosum(executable: tool, checkout: URL(fileURLWithPath: chat.session.checkout, isDirectory: true))
        return Task {
            defer { foregroundChats[id]?.session.sendingSteering = false }
            do {
                try await command.steer(run, text: text)
                foregroundChats[id]?.session.steering.append(text)
            } catch {
                restoreDraft(original, [], to: key)
                foregroundChats[id]?.session.steeringError = error.localizedDescription
            }
        }
    }

    private func moveDraft(from origin: ComposerKey, to target: ComposerKey) {
        if let text = drafts.removeValue(forKey: origin) { drafts[target] = text }
        if let files = draftAttachments.removeValue(forKey: origin) { draftAttachments[target] = files }
    }

    private func finish(_ id: UUID, request: ComposerMessage, project: String?) async {
        processes[id] = nil
        guard let chat = foregroundChats[id] else { return }
        let session = chat.session
        let key = chat.origin
        if request.message.skill == nil, session.runID == nil, session.exitStatus != 0 {
            restoreDraft(request.draft, request.attachments, to: key)
        }
        guard !chat.awaitingWorktree else {
            if let project, project == selectedProject { await reloadProjectThreads().value }
            return
        }
        if let run = session.runID {
            addRun(run, checkout: session.checkout)
            // A bridge probe can have seen this run before its acceptance reached the app.
            hostedRuns.removeAll { $0.notOwned && $0.runID == run && Self.sameDirectory($0.checkout, session.checkout) }
        }
        let target = ComposerKey(checkout: session.checkout, conversation: session.conversationID)
        invalidateTurns(target)
        if !session.stopRequested, session.exitStatus != 130 {
            noteFinished(conversation: session.conversationID, isStart: session.isStart && key.checkout == session.checkout,
                         checkout: session.checkout, prompt: session.text, failed: session.exitStatus != 0)
        }
        guard selectedCheckout?.path == session.checkout else {
            if let project, project == selectedProject { await reloadProjectThreads().value }
            return
        }
        let conversationsLoad = reloadConversations()
        let timelineLoad = reloadTimeline()
        if detail == session.conversationID.map(Detail.conversation) { await reloadDetail().value }
        await conversationsLoad.value
        await timelineLoad.value
        guard session.isStart, let conversation = session.conversationID,
              conversations.value?.contains(where: { $0.id == conversation }) == true,
              composerKey == key, foregroundChatID == id, !showingAssistantChat, !showingSettings else { return }
        moveDraft(from: key, to: target)
        await selectDetail(.conversation(conversation), savedTurns: nil).value
    }

}

extension Checkout {
    /// Commands can run in it.
    public var isUsable: Bool { !isBare && !isPrunable }
}
