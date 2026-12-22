import CallosumKit
import Foundation
import Observation

/// Edits one assistant of one personal host. The target never changes, so a
/// draft or a late answer cannot reach another assistant, even one with the same
/// name or ID. Every request goes to the host; opening it only reads.
@MainActor @Observable
final class HostedAssistantEditor {
    let host: String
    let id: String
    /// The last record read stays while the host is unreachable.
    private(set) var detail: Loadable<AssistantDetail> = .idle
    /// Every project of the host, to offer in Add Project.
    private(set) var allProjects: Loadable<[ProjectSummary]> = .idle
    /// Why the latest read failed although an earlier one is shown.
    private(set) var readFailure: String?
    /// Why the latest change failed.
    private(set) var actionError: String?
    private(set) var isChanging = false
    var memoryDraft = ""
    var objective = ""
    let profile: AssistantProfileEditor

    @ObservationIgnored private let connection: @MainActor () async throws -> PersonalHostCommand
    @ObservationIgnored private var reading: Task<Void, Never>?

    init(host: String, id: String, connection: @escaping @MainActor () async throws -> PersonalHostCommand) {
        self.host = host
        self.id = id
        self.connection = connection
        profile = AssistantProfileEditor {
            try await connection().assistantProfile(id: id)
        } write: { instructions, skills, revision in
            try await connection().setAssistantProfile(id: id, instructions: instructions, skills: skills, revision: revision)
        }
    }

    @discardableResult
    func reload() -> Task<Void, Never> {
        reading?.cancel()
        if detail.value == nil { detail = .loading }
        if allProjects.value == nil { allProjects = .loading }
        let task = Task {
            do {
                let command = try await connection()
                async let projects = command.projects()
                let saved = try await command.assistantDetail(id: id)
                guard !Task.isCancelled else { return }
                detail = .loaded(saved)
                readFailure = nil
                let all: Loadable<[ProjectSummary]>
                do { all = .loaded(try await projects) } catch { all = .failed(error.localizedDescription) }
                guard !Task.isCancelled else { return }
                allProjects = all
            } catch {
                guard !Task.isCancelled else { return }
                if detail.value == nil { detail = .failed(error.localizedDescription) } else { readFailure = error.localizedDescription }
                if allProjects.value == nil { allProjects = .failed(error.localizedDescription) }
            }
        }
        reading = task
        return task
    }

    /// Projects of the host the assistant isn't assigned to yet.
    var unassignedProjects: [ProjectSummary] {
        let assigned = Set(detail.value?.projects.map(\.id) ?? [])
        return (allProjects.value ?? []).filter { !assigned.contains($0.id) }
    }

    var canChange: Bool { detail.value != nil && !isChanging }
    /// The host checks for active work again.
    var canRemove: Bool {
        canChange && detail.value?.responsibilities.contains { $0.work.contains(where: \.live) } != true
    }
    var canRemember: Bool { canChange && !Self.trimmed(memoryDraft).isEmpty }
    var canAssign: Bool { canChange && !Self.trimmed(objective).isEmpty }

    func remember() async {
        let text = Self.trimmed(memoryDraft)
        guard canRemember, await change({ [id] in try await $0.remember(assistantID: id, text: text) }) else { return }
        if Self.trimmed(memoryDraft) == text { memoryDraft = "" }
    }

    func setProject(_ project: String, assigned: Bool) async {
        guard canChange else { return }
        await change { [id] in try await $0.setProject(id: project, assigned: assigned, for: id) }
    }

    /// Records a responsibility on the host. Starts nothing.
    func assign() async {
        let text = Self.trimmed(objective)
        guard canAssign, await change({ [id] in try await $0.assign(to: id, objective: text) }) else { return }
        if Self.trimmed(objective) == text { objective = "" }
    }

    func end(_ responsibility: Responsibility) async {
        guard canChange, responsibility.isActive else { return }
        await change { [id] in try await $0.endResponsibility(responsibility.id, of: id) }
    }

    /// Returns whether the host archived the assistant.
    func remove() async -> Bool {
        guard canRemove else { return false }
        return await change(rereads: false) { [id] in try await $0.removeAssistant(id: id) }
    }

    /// Returns whether the host confirmed the change. It may have made one whose
    /// answer was lost, so its record is read again either way.
    @discardableResult
    private func change(rereads: Bool = true, _ work: (PersonalHostCommand) async throws -> Void) async -> Bool {
        isChanging = true
        actionError = nil
        defer { isChanging = false }
        do {
            try await work(try await connection())
        } catch {
            actionError = error.localizedDescription
            await reload().value
            return false
        }
        if rereads { await reload().value }
        return true
    }

    private static func trimmed(_ text: String) -> String { text.trimmingCharacters(in: .whitespacesAndNewlines) }
}
