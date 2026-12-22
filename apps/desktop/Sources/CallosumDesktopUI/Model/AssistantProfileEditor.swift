import CallosumKit
import Foundation
import Observation

/// Identifies both the profile and the command environment used to read and save it.
struct AssistantProfileTarget: Hashable {
    let id: String
    let executable: URL
    let checkout: URL
}

/// The draft belongs to this editor's fixed target, never to the current sidebar selection.
@MainActor @Observable
final class AssistantProfileEditor {
    typealias Save = (_ instructions: String, _ skills: [String], _ revision: String) async throws -> AssistantProfile
    @ObservationIgnored private let read: () async throws -> AssistantProfile
    @ObservationIgnored private let write: Save
    private(set) var profile: Loadable<AssistantProfile> = .idle
    var instructions = ""
    private(set) var skills: [String] = []
    private(set) var isSaving = false
    private(set) var saveError: String?

    /// `read` and `write` must always address the same assistant of the same runtime.
    init(read: @escaping () async throws -> AssistantProfile, write: @escaping Save) {
        self.read = read
        self.write = write
    }

    convenience init(target: AssistantProfileTarget) {
        let command = Callosum(executable: target.executable, checkout: target.checkout)
        self.init {
            try await command.assistantProfile(id: target.id)
        } write: { instructions, skills, revision in
            try await command.setAssistantProfile(id: target.id, instructions: instructions, skills: skills, revision: revision)
        }
    }

    func load() async {
        guard profile.value == nil else { return }
        if case .loading = profile { return }
        profile = .loading
        do {
            let saved = try await read()
            try Task.checkCancellation()
            apply(saved)
        } catch is CancellationError {
            profile = .idle
        } catch {
            profile = .failed(error.localizedDescription)
        }
    }

    /// Shows an outside edit, but never replaces a draft: saving one based on an
    /// older revision is refused instead.
    func refresh() async {
        guard let shown = profile.value else { return await load() }
        guard !canSave, !isSaving, let saved = try? await read() else { return }
        guard !Task.isCancelled, !canSave, !isSaving, profile.value == shown else { return }
        apply(saved)
    }

    /// Discards the draft and reads the profile again, for example after an outside edit.
    func reload() async {
        guard !isSaving else { return }
        profile = .idle
        saveError = nil
        await load()
    }

    var skillNames: [String] {
        guard let saved = profile.value else { return [] }
        // Include previously saved skills even if they can no longer be selected.
        return Set(saved.available + saved.skills).sorted()
    }

    func isAvailable(_ name: String) -> Bool { profile.value?.available.contains(name) == true }

    func setSkill(_ name: String, selected: Bool) {
        guard profile.value != nil, !isSaving else { return }
        if selected {
            if isAvailable(name), !skills.contains(name) { skills.append(name) }
        } else {
            skills.removeAll { $0 == name }
        }
    }

    var canSave: Bool {
        guard let saved = profile.value, !isSaving else { return false }
        return !instructions.utf8.elementsEqual(saved.instructions.utf8) || skills != saved.skills
    }

    func revert() {
        guard let saved = profile.value, !isSaving else { return }
        apply(saved)
    }

    func save() async {
        guard canSave, let loaded = profile.value else { return }
        isSaving = true
        saveError = nil
        defer { isSaving = false }
        do {
            let saved = try await write(instructions, skills, loaded.revision)
            apply(saved)
        } catch {
            saveError = error.localizedDescription
        }
    }

    private func apply(_ saved: AssistantProfile) {
        instructions = saved.instructions
        skills = saved.skills
        profile = .loaded(saved)
        saveError = nil
    }
}
