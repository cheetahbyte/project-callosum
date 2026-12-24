import SwiftUI

struct ContentColumn: View {
    let model: AppModel

    var body: some View {
        if model.showingSettings {
            SettingsView(model: model).modifier(FadesUnderToolbar())
        } else if let chat = model.standaloneChat {
            StandaloneAssistantChatView(chat: chat, app: model).id(ObjectIdentifier(chat))
                .modifier(FadesUnderToolbar())
                .toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
        } else if let chat = model.agentChats.selected {
            ProjectAgentChatView(chat: chat, app: model).id(ObjectIdentifier(chat))
                .modifier(FadesUnderToolbar())
                .toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
        } else {
            Settled(value: { WindowTitle(model) }) { title in
                IsolatedView(content: ProjectDetail(model: model)
                    // Fill the column, or the fade lands on a small centered placeholder.
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .modifier(FadesUnderToolbar()))
                    .ignoresSafeArea(.container, edges: .top)
                    .toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
                    .navigationTitle(title.title)
                    .navigationSubtitle(title.subtitle)
            }
        }
    }
}

private struct WindowTitle: Equatable {
    let title: String
    /// The checkout, its branch and any model chosen for the next message.
    let subtitle: String

    @MainActor init(_ model: AppModel) {
        title = model.detailTitle
        let place = model.detailSubtitle
                let choice = model.composerModelChoice.trimmed
        let target = [choice.upstream, choice.model].filter { !$0.isEmpty }.joined(separator: "/")
        subtitle = place.isEmpty ? "" : [place, model.selectedCheckout?.branch ?? "", target, choice.effort?.rawValue ?? ""]
            .filter { !$0.isEmpty }.joined(separator: " · ")
    }
}

private struct ProjectDetail: View {
    let model: AppModel
    @State private var isMounted = false

    var body: some View {
        if model.detail != nil, !isMounted {
            // Let the first opened project's chats appear before building the composer.
            Color.clear.task {
                await nextFrame()
                isMounted = true
            }
        } else {
            detail
        }
    }

    @ViewBuilder private var detail: some View {
        switch model.detail {
        case nil:
            emptyState
        case .conversation(let id):
            ConversationDetail(model: model, id: id)
        case .run(let id):
            RunDetail(model: model, id: id)
        case .file(let path):
            FileDetail(model: model, path: path)
        case .newConversation:
            ConversationDetail(model: model, id: nil)
        }
    }

    @ViewBuilder private var emptyState: some View {
        if model.selectedProject == nil {
            WelcomeView(model: model)
        } else if model.selectedCheckout != nil {
            ContentUnavailableView {
                Label("Start a Conversation", systemImage: "bubble.left.and.bubble.right")
            } description: {
                Text("Ask a question, share an idea, or pick up a conversation from the sidebar.")
            } actions: {
                Button("New Conversation") { model.newConversation() }
                    .buttonStyle(.glassProminent)
                    .keyboardShortcut(.defaultAction)
            }
        } else {
            switch model.checkouts {
            case .idle, .loading:
                LoadingView(title: "Opening Project…")
            case .failed, .loaded:
                ContentUnavailableView {
                    Label("Project Unavailable", systemImage: "folder.badge.questionmark")
                } description: {
                    Text("Make sure the project folder is available, then refresh to try again.")
                } actions: {
                    Button("Refresh") { model.refresh() }
                }
            }
        }
    }
}
