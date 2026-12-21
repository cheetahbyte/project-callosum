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
            SidebarCommands()
            CommandGroup(after: .newItem) {
                Button("New Conversation") { model.newConversation() }
                    .keyboardShortcut("n")
                    .disabled(model.selectedCheckout == nil)
                Button("Add Project\u{2026}") { model.isAddingProject = true }
                    .keyboardShortcut("o")
            }
            CommandGroup(after: .sidebar) {
                Button(model.isInspectorShown ? "Hide Inspector" : "Show Inspector") { model.isInspectorShown.toggle() }
                    .keyboardShortcut("i", modifiers: [.command, .option])
                Button("Review Changes") {
                    model.inspectorTab = .review
                    model.isInspectorShown = true
                }
                .keyboardShortcut("r", modifiers: [.command, .shift])
                .disabled(model.selectedCheckout == nil)
                Button("Show Activity") {
                    model.inspectorTab = .activity
                    model.isInspectorShown = true
                }
                .keyboardShortcut("a", modifiers: [.command, .shift])
                .disabled(model.selectedCheckout == nil)
                Button("Show Inbox") {
                    model.inspectorTab = .inbox
                    model.isInspectorShown = true
                }
                .keyboardShortcut("i", modifiers: [.command, .shift])
                .disabled(model.selectedCheckout == nil)
                Divider()
                Button("Refresh") { model.refresh() }
                    .keyboardShortcut("r")
            }
            CommandMenu("Go") {
                Button("Previous Conversation") { model.openAdjacentConversation(-1) }
                    .keyboardShortcut(.upArrow, modifiers: [.command, .option])
                    .disabled(model.conversations.value?.isEmpty != false)
                Button("Next Conversation") { model.openAdjacentConversation(1) }
                    .keyboardShortcut(.downArrow, modifiers: [.command, .option])
                    .disabled(model.conversations.value?.isEmpty != false)
                Button("Back to Conversation") { model.returnToConversation() }
                    .keyboardShortcut("[")
                    .disabled(!model.canReturnToConversation)
                Divider()
                Button("Focus Composer") { model.focusComposer() }
                    .keyboardShortcut("l")
                    .disabled(!model.canFocusComposer)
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
                .navigationSplitViewColumnWidth(min: 210, ideal: 245, max: 340)
        } detail: {
            DetailColumn(model: model)
                .inspector(isPresented: $model.isInspectorShown) {
                    InspectorView(model: model)
                        .inspectorColumnWidth(min: 240, ideal: 300, max: 460)
                }
        }
        .navigationSubtitle(model.selectedCheckout.map { $0.branch ?? $0.name } ?? "")
        .toolbar {
            if model.canReturnToConversation, let target = model.returnDetail {
                ToolbarItem(placement: .navigation) {
                    Button { model.returnToConversation() } label: {
                        Label("Back to Conversation", systemImage: "chevron.backward")
                    }
                    .help("Back to \(Self.title(of: target, model)) (\u{2318}[)")
                }
            }
            ToolbarItem(placement: .status) {
                HostStatusLabel(model: model)
            }
            ToolbarItemGroup(placement: .primaryAction) {
                Button { model.assistants.isPresented = true } label: {
                    Label("Assistants", systemImage: "person.crop.circle")
                }
                .help("Assistants of this checkout")
                .disabled(model.selectedCheckout == nil)
                Button { model.refresh() } label: {
                    Label("Refresh", systemImage: "arrow.clockwise")
                }
                .help("Refresh (\u{2318}R)")
                .disabled(model.selectedProject == nil)
                Button { model.isInspectorShown.toggle() } label: {
                    Label("Inspector", systemImage: "sidebar.trailing")
                }
                .help("Review, activity and inbox (\u{2325}\u{2318}I)")
            }
        }
        .fileImporter(isPresented: $model.isAddingProject, allowedContentTypes: [.folder]) { result in
            if case .success(let url) = result { model.addProject(url) }
        }
        .sheet(item: $model.confirmation) { _ in
            ConfirmFollowUpSheet(model: model)
        }
        .sheet(isPresented: Bindable(model.assistants).isPresented, onDismiss: model.cancelAssistantResultOpen) {
            AssistantsPanel(model: model)
        }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.willTerminateNotification)) { _ in
            // Let the command record cancellation instead of orphaning it.
            // Only a local run, a child of this app, is stopped: hosted runs
            // belong to their host and continue; only following them ends.
            model.stopFollowUp()
            model.detachHostedRuns()
            model.assistants.stopTrigger()
        }
        .frame(minWidth: 760, minHeight: 520)
    }

    static func title(of detail: Detail, _ model: AppModel) -> String {
        switch detail {
        case .conversation(let id): model.title(of: id)
        case .newConversation: "New Conversation"
        case .run(let id): id
        case .file(let path): (path as NSString).lastPathComponent
        }
    }
}

struct DetailColumn: View {
    let model: AppModel

    var body: some View {
        switch model.detail {
        case nil:
            if model.selectedCheckout == nil {
                ContentUnavailableView("No Checkout Selected", systemImage: "arrow.triangle.branch",
                                       description: Text("Choose a project and one of its checkouts in the sidebar."))
            } else {
                ContentUnavailableView {
                    Label("No Conversation Open", systemImage: "bubble.left.and.bubble.right")
                } description: {
                    Text("Choose a conversation in the sidebar, or start a new one in this checkout.")
                } actions: {
                    Button("New Conversation") { model.newConversation() }
                        .keyboardShortcut(.defaultAction)
                }
            }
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
