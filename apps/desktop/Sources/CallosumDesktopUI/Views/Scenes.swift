import AppKit
import SwiftUI

/// The app's window, settings and menu commands.
public struct CallosumScenes: Scene {
    let model: AppModel

    public init(model: AppModel) {
        self.model = model
    }

    public var body: some Scene {
        Window("Callosum", id: "main") {
            RootView(model: model)
        }
        .commands {
            CommandGroup(after: .newItem) {
                Button("New Conversation") { model.newConversation() }
                    .keyboardShortcut("n")
                    .disabled(model.selectedCheckout == nil)
                Button("Add Project\u{2026}") { model.isAddingProject = true }
                    .keyboardShortcut("o")
            }
            CommandGroup(after: .sidebar) {
                Button("Refresh") { model.refresh() }
                    .keyboardShortcut("r")
            }
        }
        Settings {
            SettingsView(model: model)
        }
    }
}

struct RootView: View {
    @Bindable var model: AppModel

    var body: some View {
        NavigationSplitView {
            SidebarView(model: model)
                .navigationSplitViewColumnWidth(min: 200, ideal: 240)
        } content: {
            ContentColumn(model: model)
                .navigationSplitViewColumnWidth(min: 260, ideal: 320)
        } detail: {
            DetailColumn(model: model)
        }
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button { model.assistants.isPresented = true } label: {
                    Label("Assistants", systemImage: "person.crop.circle")
                }
                .help("Assistants of this checkout")
                .disabled(model.selectedCheckout == nil)
            }
            ToolbarItem(placement: .primaryAction) {
                Button { model.refresh() } label: {
                    Label("Refresh", systemImage: "arrow.clockwise")
                }
                .help("Refresh (\u{2318}R)")
                .disabled(model.selectedProject == nil)
            }
        }
        .fileImporter(isPresented: $model.isAddingProject, allowedContentTypes: [.folder]) { result in
            if case .success(let url) = result { model.addProject(url) }
        }
        .sheet(item: $model.confirmation) { _ in
            ConfirmFollowUpSheet(model: model)
        }
        .sheet(isPresented: Bindable(model.assistants).isPresented) {
            AssistantsPanel(assistants: model.assistants, checkoutName: model.selectedCheckout?.name ?? "checkout")
        }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.willTerminateNotification)) { _ in
            // Let the command record cancellation instead of orphaning it.
            model.stopFollowUp()
            model.assistants.stopTrigger()
        }
        .frame(minWidth: 960, minHeight: 600)
    }
}

struct DetailColumn: View {
    let model: AppModel

    var body: some View {
        switch model.detail {
        case nil:
            ContentUnavailableView("Nothing Selected", systemImage: "sidebar.squares.right",
                                   description: Text("Choose a conversation, a run or a changed file."))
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
}
