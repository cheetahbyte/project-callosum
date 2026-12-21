import SwiftUI

struct ContentColumn: View {
    let model: AppModel

    var body: some View {
        if model.assistants.isPresented {
            AssistantsPanel(model: model)
        } else if let chat = model.agentChats.selected {
            ProjectAgentChatView(chat: chat, app: model).id(ObjectIdentifier(chat))
        } else {
            projectDetail
        }
    }

    @ViewBuilder private var projectDetail: some View {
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
            ContentUnavailableView("Choose a Project", systemImage: "folder",
                                   description: Text("Select a project in the sidebar to see its conversations."))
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
