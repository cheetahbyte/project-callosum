import CallosumKit
import SwiftUI

// Only the main chat supplies a target. Cached Markdown never carries an identity or an action.
struct AvatarChat {
    let chat: StandaloneAssistantChat
    let app: AppModel

    /// The latest listing of this Mac wins; a host's chat follows its own host's.
    @MainActor var current: AssistantAvatar? {
        guard chat.host == nil else { return chat.assistant.avatar }
        return app.assistants.assistants.value?.first { $0.id == chat.assistant.id }?.avatar
    }

    /// Saves the look where the assistant lives. Returns why it could not.
    @MainActor func apply(_ look: AssistantAvatar) async -> String? {
        guard app.standaloneChat === chat, chat.isActive == true else {
            return "This chat is no longer available. Open it again."
        }
        var failure: String?
        if let address = chat.host {
            do { try await chat.applyAvatar(look) } catch { failure = error.localizedDescription }
            // Also after a failure: the host may have saved it before the connection ended.
            if chat.isActive == true, let host = app.personalHosts.hosts.first(where: { $0.address == address }) {
                await host.reload(executable: app.callosum).value
            }
        } else {
            await app.assistants.setAvatar(look, for: chat.assistant.id) { failure = $0 }.value
        }
        return failure
    }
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
        let applied = target.current == look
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
                        saving = true
                        error = nil
                        Task {
                            error = await target.apply(look)
                            saving = false
                        }
                    }
                    .accessibilityLabel("Apply avatar to \(chat.assistant.name)")
                    .buttonStyle(.borderedProminent)
                    .disabled((chat.host == nil && app.assistants.isChanging) || saving || previewFailed)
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
