import SwiftUI

struct AssistantProfileSection: View {
    @State private var editor: AssistantProfileEditor

    init(target: AssistantProfileTarget) {
        _editor = State(initialValue: AssistantProfileEditor(target: target))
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
                }
            }
        }
        .task { await editor.load() }
    }

    private var fields: some View {
        @Bindable var editor = editor
        return VStack(alignment: .leading, spacing: 12) {
            VStack(alignment: .leading, spacing: 4) {
                Text("Instructions").font(.subheadline.bold()).accessibilityAddTraits(.isHeader)
                Text("Guide future turns in this assistant’s project chats.")
                    .foregroundStyle(.secondary)
                TextEditor(text: $editor.instructions)
                    .font(.body)
                    .frame(height: 110)
                    .border(.separator)
                    .accessibilityLabel("Instructions")
            }
            VStack(alignment: .leading, spacing: 6) {
                Text("User Skills").font(.subheadline.bold()).accessibilityAddTraits(.isHeader)
                if editor.skillNames.isEmpty {
                    Text("No user skills are available.").foregroundStyle(.secondary)
                }
                if editor.skills.contains(where: { !editor.isAvailable($0) }) {
                    Text("Deselect unavailable skills before saving.").foregroundStyle(.secondary)
                }
                ForEach(editor.skillNames, id: \.self) { name in
                    let available = editor.isAvailable(name)
                    Toggle(isOn: Binding(
                        get: { editor.skills.contains(name) },
                        set: { editor.setSkill(name, selected: $0) }
                    )) {
                        if available { Text(name) } else { Text("\(name) (Unavailable)") }
                    }
                    .toggleStyle(.checkbox)
                    .disabled(!available && !editor.skills.contains(name))
                }
            }
        }
    }
}
