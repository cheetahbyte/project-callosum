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
    private let target: AssistantProfileTarget
    private(set) var profile: Loadable<AssistantProfile> = .idle
    var instructions = ""
    private(set) var skills: [String] = []
    private(set) var isSaving = false
    private(set) var saveError: String?

    init(target: AssistantProfileTarget) {
        self.target = target
    }

    private var command: Callosum { Callosum(executable: target.executable, checkout: target.checkout) }

    func load() async {
        guard profile.value == nil else { return }
        if case .loading = profile { return }
        profile = .loading
        do {
            let saved = try await command.assistantProfile(id: target.id)
            try Task.checkCancellation()
            apply(saved)
        } catch is CancellationError {
            profile = .idle
        } catch {
            profile = .failed(error.localizedDescription)
        }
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
            let saved = try await command.setAssistantProfile(id: target.id, instructions: instructions, skills: skills, revision: loaded.revision)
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
