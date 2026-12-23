import CallosumKit
import Foundation
import Observation

/// Where assistant commands run: the `callosum` binary and the selected
/// checkout.
public struct AssistantsContext: Sendable, Equatable {
    public var executable: URL
    public var checkout: Checkout
    public var canWork: Bool

    public init(executable: URL, checkout: Checkout, canWork: Bool = true) {
        self.executable = executable
        self.checkout = checkout
        self.canWork = canWork
    }

    /// The same place: a refresh that only moves the checkout's HEAD does
    /// not make an answer stale.
    public static func == (a: Self, b: Self) -> Bool {
        a.executable == b.executable && a.checkout.path == b.checkout.path && a.canWork == b.canWork
    }
}

/// A trigger the user asked for and must confirm before anything is launched.
public struct TriggerConfirmation: Identifiable, Equatable, Sendable {
    public let id = UUID()
    public let assistant: String
    public let responsibilityID: String
    public let objective: String
    /// The exact checkout path the command will run in.
    public let checkout: String
}

/// The assistants panel: list, create, inspect and, on explicit request,
/// assign and trigger. Every fact comes from the `callosum` command; the
/// model decides nothing the command decides. Nothing here runs on its own:
/// opening the panel only reads, and work starts only after `confirmTrigger`.
@MainActor @Observable
public final class AssistantsModel {
    public private(set) var assistants: Loadable<[Assistant]> = .idle
    public private(set) var selected: String?
    public private(set) var detail: Loadable<AssistantDetail> = .idle
    /// Every project of the data directory, to offer in Add Project.
    public private(set) var allProjects: Loadable<[ProjectSummary]> = .idle
    public var newName = ""
    public var objective = ""
    var memoryDraft = ""
    /// The command's message about the last failed change.
    public private(set) var actionError: String?
    public private(set) var isChanging = false
    public var confirmation: TriggerConfirmation?
    public private(set) var session: FollowUpSession?

    @ObservationIgnored private let context: @MainActor () -> AssistantsContext?
    @ObservationIgnored private var listTask: Task<Void, Never>?
    @ObservationIgnored private var listedExecutable: URL?
    @ObservationIgnored private var detailTask: Task<Void, Never>?
    @ObservationIgnored private var process: FollowUp?

    /// `context` returns where commands run now, or nil when there is no
    /// `callosum` or no selected checkout.
    public init(context: @escaping @MainActor () -> AssistantsContext?) {
        self.context = context
    }

    public var isTriggerRunning: Bool { session?.isRunning == true }

    // MARK: Reading

    /// Lists the assistants again and the selected one's detail.
    @discardableResult
    public func reload() -> Task<Void, Never> {
        listTask?.cancel()
        let now = context()
        if listedExecutable != now?.executable {
            listedExecutable = now?.executable
            assistants = .idle
        }
        guard let now else {
            assistants = .idle
            detail = .idle
            return Task {}
        }
        if assistants.value == nil { assistants = .loading }
        let task = Task {
            let result = await Self.attempt { try await Callosum(executable: now.executable, checkout: now.checkout.url).assistants() }
            // Listing is global to the binary's data directory, not the checkout.
            guard !Task.isCancelled, context()?.executable == now.executable else { return }
            assistants = result
            if let name = selected, result.value?.contains(where: { $0.name == name }) == false { selected = nil }
            if selected == nil { detail = .idle }
            if selected != nil { await reloadDetail().value }
        }
        listTask = task
        return task
    }

    @discardableResult
    public func select(_ name: String?) -> Task<Void, Never> {
        if name != selected {
            detail = .idle
            memoryDraft = ""
            actionError = nil
        }
        selected = name
        return reloadDetail()
    }

    @discardableResult
    private func reloadDetail() -> Task<Void, Never> {
        detailTask?.cancel()
        guard let name = selected, let now = context() else { return Task {} }
        if detail.value == nil { detail = .loading }
        let task = Task {
            let tool = Callosum(executable: now.executable, checkout: now.checkout.url)
            async let loaded = Self.attempt { try await tool.assistant(named: name) }
            async let projects = Self.attempt { try await tool.projects() }
            let (result, all) = await (loaded, projects)
            guard !Task.isCancelled, context() == now, selected == name else { return }
            detail = result
            allProjects = all
        }
        detailTask = task
        return task
    }

    // MARK: Changing assistants

    /// Whether removal can be requested for the selection. The command
    /// checks for active work again, including work not visible here.
    public var canRemove: Bool {
        guard context() != nil, let selected, !selected.isBlank, !isChanging, !isTriggerRunning else { return false }
        return detail.value?.responsibilities.contains { $0.work.contains(where: \.live) } != true
    }

    /// Removes the named assistant only if it is still selected and eligible.
    /// Success clears its selection and reloads the list; refusal sets `actionError`.
    @discardableResult
    public func remove(_ name: String) -> Task<Void, Never> {
        guard selected == name, canRemove, let now = context() else { return Task {} }
        return change(now) { try await $0.removeAssistant(named: name) } done: { [self] in
            guard context() == now else { return }
            if confirmation?.assistant == name { confirmation = nil }
            if selected == name { await select(nil).value }
        }
    }

    public var canCreate: Bool { context() != nil && !isChanging && !newName.isBlank }

    /// Creates the assistant named `newName`, then selects it. It records
    /// only the name; no run starts.
    @discardableResult
    public func create() -> Task<Void, Never> {
        guard canCreate, let now = context() else { return Task {} }
        let name = newName.trimmingCharacters(in: .whitespacesAndNewlines)
        return change(now) { try await $0.createAssistant(named: name) } done: { [self] in
            newName = ""
            await select(name).value
        }
    }

    public var canAssign: Bool { context()?.canWork == true && selected != nil && !isChanging && !objective.isBlank }

    /// Gives the selected assistant a responsibility in the selected
    /// checkout. It starts nothing: triggering is a separate request.
    @discardableResult
    public func assign() -> Task<Void, Never> {
        guard canAssign, let now = context(), let name = selected else { return Task {} }
        let text = objective
        return change(now) { try await $0.assign(to: name, objective: text) } done: { [self] in
            objective = ""
            await reloadDetail().value
        }
    }

    var canRemember: Bool { context() != nil && selected != nil && !isChanging && !memoryDraft.isBlank }
    var workCheckout: Checkout? { context().flatMap { $0.canWork ? $0.checkout : nil } }
    var canLoad: Bool { context() != nil }

    var profileTarget: AssistantProfileTarget? {
        guard let id = detail.value?.assistant.id, let now = context() else { return nil }
        return AssistantProfileTarget(id: id, executable: now.executable, checkout: now.checkout.url)
    }

    func discoverModels() async throws -> ModelCatalog {
        guard let now = context() else { throw CommandError.invalidRequest("Choose Callosum in Settings.") }
        return try await ModelCatalog.load(executable: now.executable, checkout: now.checkout.url, hosted: false)
    }

    @discardableResult
    func remember() -> Task<Void, Never> {
        guard canRemember, let now = context(), let name = selected else { return Task {} }
        let text = memoryDraft.trimmingCharacters(in: .whitespacesAndNewlines)
        return change(now) { try await $0.remember(assistant: name, text: text) } done: { [self] in
            if selected == name, memoryDraft.trimmingCharacters(in: .whitespacesAndNewlines) == text { memoryDraft = "" }
        }
    }

    /// Saves the chat assistant’s look independently of the Settings selection. Starts no work.
    @discardableResult
    func setAvatar(
        _ avatar: AssistantAvatar, for id: String, onFailure: @escaping @MainActor (String) -> Void
    ) -> Task<Void, Never> {
        guard !isChanging, let now = context(), listedExecutable == now.executable,
              assistants.value?.contains(where: { $0.id == id }) == true else {
            onFailure("Couldn’t apply the avatar. Refresh and try again.")
            return Task {}
        }
        return change(now, onFailure: onFailure) { try await $0.setAvatar(avatar, for: id) } done: {}
    }

    /// Projects the selected assistant isn't assigned to yet.
    var unassignedProjects: [ProjectSummary] {
        let assigned = Set(detail.value?.projects.map(\.id) ?? [])
        return (allProjects.value ?? []).filter { !assigned.contains($0.id) }
    }

    var canChangeProjects: Bool { context() != nil && selected != nil && !isChanging }

    /// Assigns the selected assistant to a project or removes it. Starts no work.
    @discardableResult
    func setProject(_ project: String, assigned: Bool) -> Task<Void, Never> {
        guard canChangeProjects, let now = context(), let name = selected else { return Task {} }
        return change(now) { try await $0.setProject(project, assigned: assigned, for: name) } done: {}
    }

    private func change(
        _ now: AssistantsContext, onFailure: (@MainActor (String) -> Void)? = nil,
        _ work: @escaping @Sendable (Callosum) async throws -> Void,
        done: @escaping @MainActor () async -> Void
    ) -> Task<Void, Never> {
        isChanging = true
        if onFailure == nil { actionError = nil }
        return Task {
            defer { isChanging = false }
            do {
                try await work(Callosum(executable: now.executable, checkout: now.checkout.url))
            } catch {
                if let onFailure { onFailure(error.localizedDescription) }
                else { actionError = error.localizedDescription }
                return
            }
            // The record is saved whichever checkout is selected now; show it
            // only for the one it was made in.
            await done()
            await reload().value
        }
    }

    // MARK: Triggering

    /// Whether `responsibility` may be triggered here: active, assigned in
    /// the selected checkout, and nothing else running. The command decides
    /// again and refuses otherwise.
    public func canTrigger(_ responsibility: Responsibility) -> Bool {
        guard let now = context(), now.canWork, responsibility.isActive, !isChanging, !isTriggerRunning else { return false }
        return Self.sameDirectory(responsibility.workspace, now.checkout.path)
    }

    /// Opens the confirmation. Launches nothing.
    public func requestTrigger(_ responsibility: Responsibility) {
        guard canTrigger(responsibility), let now = context(), let name = selected else { return }
        confirmation = TriggerConfirmation(assistant: name, responsibilityID: responsibility.id,
                                           objective: responsibility.objective, checkout: now.checkout.path)
    }

    public func cancelTrigger() {
        confirmation = nil
    }

    /// Launches the confirmed trigger in the checkout the sheet named. The
    /// returned task ends after the command exits and the record is reloaded.
    @discardableResult
    public func confirmTrigger() -> Task<Void, Never>? {
        guard let request = confirmation, let now = context(), now.canWork, now.checkout.path == request.checkout, !isChanging, !isTriggerRunning else {
            confirmation = nil
            return nil
        }
        confirmation = nil
        var started = FollowUpSession(conversationID: nil, isStart: false, checkout: request.checkout, text: request.objective)
        let running: FollowUp
        do {
            running = try Callosum(executable: now.executable, checkout: now.checkout.url).trigger(request.responsibilityID)
        } catch {
            started.launchError = error.localizedDescription
            session = started
            return nil
        }
        session = started
        process = running
        return Task {
            for await event in running.events { receive(event) }
            process = nil
            await reload().value
        }
    }

    /// Interrupts the running trigger; the command records cancellation.
    public func stopTrigger() {
        guard let process, isTriggerRunning else { return }
        session?.stopRequested = true
        process.stop()
    }

    public func dismissSession() {
        if session?.isRunning == false { session = nil }
    }

    private func receive(_ event: FollowUpEvent) {
        switch event {
        case .answer(let chunk): session?.answer += chunk
        case .progress(let progress):
            session?.record(progress)
            if session?.runID == nil, let run = progress.runID { session?.runID = run }
            if progress.kind == .accepted { session?.conversationID = progress.fields["conversation"] }
            if progress.kind == .state, let state = progress.fields["state"] { session?.state = state }
        case .activity(let activity): session?.record(activity)
        case .stderr(let line): session?.lines.append(.verbatim(line))
        case .exit(let status):
            session?.work.finish()
            session?.exitStatus = status
        }
    }

    // MARK: Helpers

    /// Whether two paths name the same directory. The command stores the
    /// canonical path, the app may hold a symlinked one.
    static func sameDirectory(_ a: String, _ b: String) -> Bool {
        URL(fileURLWithPath: a).resolvingSymlinksInPath().path == URL(fileURLWithPath: b).resolvingSymlinksInPath().path
    }

    private static func attempt<Value: Sendable>(_ work: @Sendable () async throws -> Value) async -> Loadable<Value> {
        do { return .loaded(try await work()) } catch { return .failed(error.localizedDescription) }
    }
}

extension String {
    fileprivate var isBlank: Bool { trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
}
