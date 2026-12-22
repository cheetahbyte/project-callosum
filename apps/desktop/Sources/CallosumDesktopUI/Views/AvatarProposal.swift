import CallosumKit
import SwiftUI

// Only the main chat supplies a target. Cached Markdown never carries an identity or an action.
struct AvatarChat {
    let chat: StandaloneAssistantChat
    let app: AppModel
}

extension EnvironmentValues {
    @Entry var avatarChat: AvatarChat?
}

struct AvatarProposal: View {
    let look: AssistantAvatar
    let target: AvatarChat
    @State private var saving = false
    @State private var previewFailed = false
    @State private var error: String?

    var body: some View {
        let chat = target.chat
        let app = target.app
        let assistants = app.assistants
        let current = assistants.assistants.value?.first { $0.id == chat.assistant.id }?.avatar
        let applied = current == look
        let title = look.name ?? look.shape.capitalized
        VStack(spacing: 12) {
            AssistantAvatarView(avatar: look, onError: { _ in previewFailed = true })
                .frame(width: 112, height: 112)
            if previewFailed {
                Text("Couldn’t render this design. Ask for a simpler silhouette.")
                    .foregroundStyle(.secondary)
            }
            Text("\(title) · \(look.material.capitalized) · \(look.color)")
                .font(.callout).foregroundStyle(.secondary)
            HStack {
                Button("Request Changes") {
                    let prompt = "Revise the \(title) avatar (\(look.material), \(look.color)): "
                    if chat.draft.isEmpty { chat.draft = prompt }
                    app.wantsComposerFocus = true
                }
                if applied {
                    Label("Current avatar", systemImage: "checkmark")
                } else {
                    Button(saving ? "Applying…" : "Apply") {
                        guard app.standaloneChat === chat, chat.isActive == true else { return }
                        saving = true
                        error = nil
                        let save = assistants.setAvatar(look, for: chat.assistant.id) { error = $0 }
                        Task {
                            await save.value
                            saving = false
                        }
                    }
                    .accessibilityLabel("Apply avatar to \(chat.assistant.name)")
                    .buttonStyle(.borderedProminent)
                    .disabled(assistants.isChanging || saving || previewFailed)
                }
            }
            .disabled(chat.isActive != true || app.standaloneChat !== chat)
            if let error, !applied {
                Label(error, systemImage: "exclamationmark.triangle").font(.callout)
            }
        }
        .frame(maxWidth: .infinity)
        .padding([.horizontal, .bottom], 16)
        .textSelection(.disabled)
    }
}
