import SwiftUI

struct AssistantProfileSection: View {
    @State private var editor: AssistantProfileEditor

    init(target: AssistantProfileTarget) {
        _editor = State(initialValue: AssistantProfileEditor(target: target))
    }

    /// Shows an editor that outlives this view. Give the view its identity.
    init(editor: AssistantProfileEditor) {
        _editor = State(initialValue: editor)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Profile").font(.headline).accessibilityAddTraits(.isHeader)
            switch editor.profile {
            case .idle, .loading:
                ProgressView("Loading profile…").controlSize(.small)
            case .failed(let message):
                FailureView(title: "Could Not Load Profile", message: message) {
                    Task { await editor.load() }
                }
            case .loaded:
                fields.disabled(editor.isSaving)
                HStack {
                    Button("Save Profile") { Task { await editor.save() } }
                        .buttonStyle(.borderedProminent)
                        .disabled(!editor.canSave)
                    Button("Revert") { editor.revert() }.disabled(!editor.canSave)
                    if editor.isSaving { ProgressView("Saving profile…").controlSize(.small) }
                }
                if let error = editor.saveError {
                    Label(error, systemImage: "exclamationmark.triangle").textSelection(.enabled)
                    Button("Discard Draft and Reload") { Task { await editor.reload() } }
                }
            }
        }
        .task { await editor.refresh() }
    }

    private var fields: some View {
        @Bindable var editor = editor
        return VStack(alignment: .leading, spacing: 12) {
            VStack(alignment: .leading, spacing: 4) {
                Text("Instructions").font(.subheadline.bold()).accessibilityAddTraits(.isHeader)
                Text("Guide future turns in this assistant’s chats.")
                    .foregroundStyle(.secondary)
                TextEditor(text: $editor.instructions)
                    .font(.body)
                    .frame(height: 110)
                    .border(.separator)
                    .accessibilityLabel("Instructions")
            }
            // Skills are no longer picked here; only show ones an older profile still loads.
            if !editor.skills.isEmpty {
                HStack {
                    Text("Always loads \(editor.skills.joined(separator: ", "))")
                        .foregroundStyle(.secondary)
                        .textSelection(.enabled)
                    Button("Clear") {
                        for name in editor.skills { editor.setSkill(name, selected: false) }
                    }
                    .buttonStyle(.link)
                }
            }
        }
    }
}
