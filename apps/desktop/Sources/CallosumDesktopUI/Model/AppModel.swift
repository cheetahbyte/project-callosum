import CallosumKit
import Foundation
import Observation

/// Selection and loaded state of the app. Everything it shows comes from the
/// `callosum` command, `callosum-review` and `git`; it stores only the chosen
/// directory and binary paths.
@MainActor @Observable
public final class AppModel {
    static let projectsKey = "projects"
    static func binaryKey(_ binary: Binary) -> String { "binary.\(binary.rawValue)" }

    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private let environment: [String: String]
    @ObservationIgnored private let git: URL

    /// Chosen project directories, in the order they were added.
    public private(set) var projects: [String]
    /// Binary paths set in the app.
    public private(set) var binaryPaths: [Binary: String]
    /// The binaries found, by the kit's lookup order.
    public private(set) var resolved: [Binary: URL] = [:]

    public private(set) var selectedProject: String?
    public private(set) var checkouts: Loadable<[Checkout]> = .idle
    public private(set) var selectedCheckout: Checkout?
    public var tab: ContentTab = .conversations
    public private(set) var conversations: Loadable<[ConversationSummary]> = .idle
    public private(set) var review: Loadable<ReviewResult> = .idle
    /// Run IDs learned this session, newest first, by checkout path.
    public private(set) var knownRuns: [String: [String]] = [:]

    public private(set) var detail: Detail?
    public private(set) var turns: Loadable<[Turn]> = .idle
    public private(set) var run: Loadable<RunRecord> = .idle
    public private(set) var fileRuns: Loadable<[PathChange]> = .idle

    public var draft = ""
    public var confirmation: FollowUpConfirmation?
    public private(set) var followUp: FollowUpSession?
    /// Whether the open panel for a new project is shown.
    public var isAddingProject = false
    /// The latest second checkout the user asked for, from creation to result.
    public private(set) var workspaceCreation: Loadable<CreatedWorkspace> = .idle

    @ObservationIgnored private var checkoutsTask: Task<Void, Never>?
    @ObservationIgnored private var conversationsTask: Task<Void, Never>?
    @ObservationIgnored private var reviewTask: Task<Void, Never>?
    @ObservationIgnored private var detailTask: Task<Void, Never>?
    @ObservationIgnored private var process: FollowUp?

    public init(
        defaults: UserDefaults = .standard,
        environment: [String: String] = ProcessInfo.processInfo.environment,
        git: URL = URL(fileURLWithPath: "/usr/bin/git")
    ) {
        self.defaults = defaults
        self.environment = environment
        self.git = git
        projects = defaults.stringArray(forKey: Self.projectsKey) ?? []
        var paths: [Binary: String] = [:]
        for binary in Binary.allCases {
            if let path = defaults.string(forKey: Self.binaryKey(binary)), !path.isEmpty { paths[binary] = path }
        }
        binaryPaths = paths
        resolveBinaries()
    }

    // MARK: Settings

    public var callosum: URL? { resolved[.callosum] }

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
        guard resolved != before, let checkout = selectedCheckout else { return Task {} }
        return selectCheckout(checkout, detail: detail)
    }

    private func resolveBinaries() {
        let locator = BinaryLocator(configured: binaryPaths, environment: environment)
        var found: [Binary: URL] = [:]
        for binary in Binary.allCases { found[binary] = locator.locate(binary) }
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
        defaults.set(projects, forKey: Self.projectsKey)
        if selectedProject == path { selectProject(nil) }
    }

    /// Selects a project and lists its checkouts; a single usable checkout is
    /// selected for the user.
    @discardableResult
    public func selectProject(_ path: String?) -> Task<Void, Never> {
        checkoutsTask?.cancel()
        selectedProject = path
        selectCheckout(nil)
        guard let path else {
            checkouts = .idle
            return Task {}
        }
        checkouts = .loading
        let git = git
        let task = Task {
            let list = await Checkouts.list(in: URL(fileURLWithPath: path, isDirectory: true), git: git)
            guard !Task.isCancelled, selectedProject == path else { return }
            checkouts = .loaded(list)
            let usable = list.filter(\.isUsable)
            if selectedCheckout == nil, usable.count == 1 {
                await selectCheckout(usable[0]).value
            }
        }
        checkoutsTask = task
        return task
    }

    /// Selects a checkout and loads its conversations and review, then shows
    /// `detail` in it.
    @discardableResult
    public func selectCheckout(_ checkout: Checkout?, detail newDetail: Detail? = nil) -> Task<Void, Never> {
        if checkout?.path != selectedCheckout?.path {
            conversations = .idle
            review = .idle
        }
        selectedCheckout = checkout
        let detailLoad = selectDetail(newDetail)
        guard checkout != nil else {
            conversationsTask?.cancel()
            reviewTask?.cancel()
            return Task {}
        }
        let conversationsLoad = reloadConversations()
        let reviewLoad = reloadReview()
        return Task {
            await conversationsLoad.value
            await reviewLoad.value
            await detailLoad.value
        }
    }

    /// Lists the checkouts again and reloads what is shown, keeping the
    /// selection where it still exists.
    @discardableResult
    public func refresh() -> Task<Void, Never> {
        resolveBinaries()
        guard let project = selectedProject else { return Task {} }
        checkoutsTask?.cancel()
        let checkoutPath = selectedCheckout?.path
        let git = git
        let task = Task {
            let list = await Checkouts.list(in: URL(fileURLWithPath: project, isDirectory: true), git: git)
            guard !Task.isCancelled, selectedProject == project else { return }
            checkouts = .loaded(list)
            guard let checkoutPath, selectedCheckout?.path == checkoutPath else { return }
            let same = list.first { $0.path == checkoutPath }
            await selectCheckout(same, detail: same == nil ? nil : detail).value
        }
        checkoutsTask = task
        return task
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
            guard selectedCheckout?.path == source.path,
                  let linked = list.first(where: { Self.sameDirectory($0.path, created.path) }) else { return }
            await selectCheckout(linked).value
            await newConversation().value
        }
    }

    /// Clears a finished creation's result, such as a shown refusal.
    public func dismissWorkspaceCreation() {
        if workspaceCreation != .loading { workspaceCreation = .idle }
    }

    private static func sameDirectory(_ a: String, _ b: String) -> Bool {
        a == b || URL(fileURLWithPath: a).resolvingSymlinksInPath().path == URL(fileURLWithPath: b).resolvingSymlinksInPath().path
    }

    // MARK: Lists of the checkout

    @discardableResult
    public func reloadConversations() -> Task<Void, Never> {
        conversationsTask?.cancel()
        guard let checkout = selectedCheckout, let tool = callosum else {
            conversations = .idle
            return Task {}
        }
        if conversations.value == nil { conversations = .loading }
        let task = load({ try await Callosum(executable: tool, checkout: checkout.url).conversations() },
                        isCurrent: { [weak self] in self?.selectedCheckout?.path == checkout.path },
                        apply: { [weak self] in self?.conversations = $0 })
        conversationsTask = task
        return task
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

    /// The run IDs known for the selected checkout, newest first.
    public var activity: [String] {
        selectedCheckout.flatMap { knownRuns[$0.path] } ?? []
    }

    /// Adds a run ID the user entered to the selected checkout's activity.
    public func addRun(_ id: String) {
        guard let checkout = selectedCheckout else { return }
        addRun(id, checkout: checkout.path)
    }

    private func addRun(_ id: String, checkout: String) {
        let id = id.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !id.isEmpty else { return }
        var runs = knownRuns[checkout] ?? []
        runs.removeAll { $0 == id }
        runs.insert(id, at: 0)
        knownRuns[checkout] = runs
    }

    // MARK: Detail

    @discardableResult
    public func selectDetail(_ newDetail: Detail?) -> Task<Void, Never> {
        if newDetail != detail {
            draft = ""
            turns = .idle
            run = .idle
            fileRuns = .idle
        }
        detail = newDetail
        return reloadDetail()
    }

    /// Opens a run in Activity, adding it to the known runs.
    @discardableResult
    public func openRun(_ id: String) -> Task<Void, Never> {
        addRun(id)
        tab = .activity
        return selectDetail(.run(id))
    }

    @discardableResult
    public func openConversation(_ id: String) -> Task<Void, Never> {
        tab = .conversations
        return selectDetail(.conversation(id))
    }

    /// Opens the composer for a new conversation in the selected checkout.
    @discardableResult
    public func newConversation() -> Task<Void, Never> {
        guard selectedCheckout != nil else { return Task {} }
        tab = .conversations
        return selectDetail(.newConversation)
    }

    /// The selected changed file, from the loaded review.
    public var selectedFile: ReviewFile? {
        guard case .file(let path) = detail, case .loaded(.ready(let snapshot)) = review else { return nil }
        return snapshot.files.first { $0.path == path }
    }

    @discardableResult
    private func reloadDetail() -> Task<Void, Never> {
        detailTask?.cancel()
        guard let shown = detail, let checkout = selectedCheckout, let tool = callosum else { return Task {} }
        let callosum = Callosum(executable: tool, checkout: checkout.url)
        let isCurrent: @MainActor () -> Bool = { [weak self] in
            self?.detail == shown && self?.selectedCheckout?.path == checkout.path
        }
        let task: Task<Void, Never>
        switch shown {
        case .conversation(let id):
            if turns.value == nil { turns = .loading }
            task = load({ try await callosum.turns(of: id) }, isCurrent: isCurrent, apply: { [weak self] in self?.turns = $0 })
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

    /// Runs `work` and applies its result only if the selection it was
    /// started for is still current.
    private func load<Value: Sendable>(
        _ work: @escaping @Sendable () async throws -> Value,
        isCurrent: @escaping @MainActor () -> Bool,
        apply: @escaping @MainActor (Loadable<Value>) -> Void
    ) -> Task<Void, Never> {
        Task {
            let result: Loadable<Value>
            do {
                result = .loaded(try await work())
            } catch is CancellationError {
                return
            } catch {
                result = .failed(error.localizedDescription)
            }
            guard !Task.isCancelled, isCurrent() else { return }
            apply(result)
        }
    }

    // MARK: Follow-up

    /// The conversation the composer continues; nil for a new one. Not
    /// meaningful unless `composerTarget` is set.
    private var composerTarget: String?? {
        switch detail {
        case .conversation(let id): id
        case .newConversation: .some(nil)
        default: nil
        }
    }

    /// Whether the composer can ask to send its text: a follow-up in a
    /// conversation, or the first message of a new one.
    public var canRequestFollowUp: Bool {
        guard composerTarget != nil, selectedCheckout != nil, callosum != nil else { return false }
        return !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && followUp?.isRunning != true
    }

    /// Opens the confirmation for the draft. Launches nothing.
    public func requestFollowUp() {
        guard canRequestFollowUp, let target = composerTarget, let checkout = selectedCheckout else { return }
        confirmation = FollowUpConfirmation(conversationID: target, checkout: checkout.path, text: draft)
    }

    public func cancelFollowUp() {
        confirmation = nil
    }

    /// Launches the confirmed follow-up. The returned task ends after the
    /// command exits and what it changed has been reloaded.
    @discardableResult
    public func confirmFollowUp() -> Task<Void, Never>? {
        guard let request = confirmation, let tool = callosum, followUp?.isRunning != true else { return nil }
        confirmation = nil
        draft = ""
        var session = FollowUpSession(conversationID: request.conversationID, isStart: request.conversationID == nil,
                                      checkout: request.checkout, text: request.text)
        let command = Callosum(executable: tool, checkout: URL(fileURLWithPath: request.checkout, isDirectory: true))
        let started: FollowUp
        do {
            if let id = request.conversationID {
                started = try command.followUp(id, text: request.text)
            } else {
                started = try command.start(text: request.text)
            }
        } catch {
            session.launchError = error.localizedDescription
            followUp = session
            draft = request.text
            return nil
        }
        followUp = session
        process = started
        return Task {
            for await event in started.events { receive(event) }
            await finish(request)
        }
    }

    /// Interrupts the running follow-up; the command records cancellation.
    public func stopFollowUp() {
        guard let process, followUp?.isRunning == true else { return }
        followUp?.stopRequested = true
        process.stop()
    }

    public func dismissFollowUp() {
        if followUp?.isRunning == false { followUp = nil }
    }

    private func receive(_ event: FollowUpEvent) {
        switch event {
        case .answer(let chunk):
            followUp?.answer += chunk
        case .progress(let progress):
            followUp?.lines.append(.progress(progress))
            if followUp?.runID == nil, let run = progress.runID { followUp?.runID = run }
            if progress.kind == .accepted, followUp?.isStart == true, followUp?.conversationID == nil {
                followUp?.conversationID = progress.fields["conversation"]
            }
            if progress.kind == .state, let state = progress.fields["state"] { followUp?.state = state }
        case .stderr(let line):
            followUp?.lines.append(.verbatim(line))
        case .exit(let status):
            followUp?.exitStatus = status
        }
    }

    private func finish(_ request: FollowUpConfirmation) async {
        process = nil
        guard let session = followUp else { return }
        if let run = session.runID { addRun(run, checkout: request.checkout) }
        guard selectedCheckout?.path == request.checkout else { return }
        let list = reloadConversations()
        let composer: Detail = request.conversationID.map(Detail.conversation) ?? .newConversation
        guard detail == composer else {
            await list.value
            return
        }
        if session.runID == nil, session.exitStatus != 0, draft.isEmpty {
            // Refused before a run was accepted, so nothing was recorded:
            // give the text back.
            draft = request.text
        }
        if request.conversationID != nil {
            await reloadDetail().value
            await list.value
            return
        }
        await list.value
        // Open the new conversation once the command lists it as saved, in
        // the same checkout, if the user is still on the composer.
        guard let id = session.conversationID, conversations.value?.contains(where: { $0.id == id }) == true,
              selectedCheckout?.path == request.checkout, detail == .newConversation else { return }
        let typed = draft
        let load = selectDetail(.conversation(id))
        // Text typed during the run becomes the follow-up draft.
        draft = typed
        await load.value
    }
}

extension Checkout {
    /// Commands can run in it.
    public var isUsable: Bool { !isBare && !isPrunable }
}
