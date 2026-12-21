import SwiftUI

struct ContentColumn: View {
    let model: AppModel

    var body: some View {
        if model.showingSettings {
            SettingsView(model: model)
        } else if let chat = model.standaloneChat {
            StandaloneAssistantChatView(chat: chat, app: model).id(ObjectIdentifier(chat))
        } else if let chat = model.agentChats.selected {
            ProjectAgentChatView(chat: chat, app: model).id(ObjectIdentifier(chat))
        } else {
            Settled(value: { WindowTitle(model) }) { title in
                IsolatedView(content: ProjectDetail(model: model))
                    .ignoresSafeArea(.container, edges: .top)
                    .navigationTitle(title.title)
                    .navigationSubtitle(title.subtitle)
            }
        }
    }
}

private struct WindowTitle: Equatable {
    let title: String
    let subtitle: String

    @MainActor init(_ model: AppModel) {
        title = model.detailTitle
        subtitle = model.detailSubtitle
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
        if model.projects.isEmpty {
            ContentUnavailableView {
                Label("Add a Project", systemImage: "folder.badge.plus")
            } description: {
                Text("Choose a folder to start or revisit conversations in that project.")
            } actions: {
                Button("Add Project…") { model.isAddingProject = true }
                    .buttonStyle(.glassProminent)
                    .keyboardShortcut(.defaultAction)
            }
        } else if model.selectedProject == nil {
            ContentUnavailableView {
                Label("Choose a Project", systemImage: "folder")
            } description: {
                Text("Open a project to pick up a conversation or start a new one.")
            } actions: {
                if model.projects.count == 1, let path = model.projects.first {
                    Button("Open \((path as NSString).lastPathComponent)") { model.selectProject(path) }
                        .buttonStyle(.glassProminent)
                        .help(path)
                } else {
                    Menu("Open Project") {
                        ForEach(model.projects, id: \.self) { path in
                            Button((path as NSString).abbreviatingWithTildeInPath) { model.selectProject(path) }
                        }
                    }
                    .fixedSize()
                }
                Button("Add Project…") { model.isAddingProject = true }
            }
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
