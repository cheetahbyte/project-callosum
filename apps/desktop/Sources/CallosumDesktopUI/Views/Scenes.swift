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
        .defaultSize(width: 1120, height: 740)
        .windowToolbarStyle(.unified)
        .commands {
            SidebarCommands()
            CommandGroup(replacing: .appSettings) {
                Button("Settings…") { model.settingsPage = .general }
                    .keyboardShortcut(",")
            }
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
                    .disabled(model.showingSettings || model.showingAssistantChat)
                Button("Review Changes") {
                    model.inspectorTab = .review
                    model.isInspectorShown = true
                }
                .keyboardShortcut("r", modifiers: [.command, .shift])
                .disabled(model.showingSettings || model.selectedCheckout == nil || model.showingAssistantChat)
                Button("Show Activity") {
                    model.inspectorTab = .activity
                    model.isInspectorShown = true
                }
                .keyboardShortcut("a", modifiers: [.command, .shift])
                .disabled(model.showingSettings || model.selectedCheckout == nil || model.showingAssistantChat)
                Button("Show Inbox") {
                    model.inspectorTab = .inbox
                    model.isInspectorShown = true
                }
                .keyboardShortcut("i", modifiers: [.command, .shift])
                .disabled(model.showingSettings || model.selectedCheckout == nil || model.showingAssistantChat)
                Divider()
                Button("Refresh") { model.refresh() }
                    .keyboardShortcut("r")
            }
            CommandMenu("Go") {
                Button("Assistants") { model.showAssistants() }
                    .keyboardShortcut("a", modifiers: [.command, .option])
                Divider()
                Button("Previous Conversation") { model.openAdjacentConversation(-1) }
                    .keyboardShortcut(.upArrow, modifiers: [.command, .option])
                    .disabled(model.projectThreads.value?.isEmpty != false)
                Button("Next Conversation") { model.openAdjacentConversation(1) }
                    .keyboardShortcut(.downArrow, modifiers: [.command, .option])
                    .disabled(model.projectThreads.value?.isEmpty != false)
                Button(model.showingSettings ? "Back" : !model.showingAssistantChat ? "Back to Conversation" : "Back to Projects") {
                    if model.showingSettings { model.settingsPage = nil }
                    else if model.showingAssistantChat { model.closeAssistantChat() }
                    else { model.returnToConversation() }
                }
                .keyboardShortcut("[")
                .disabled(!model.showingSettings && !model.showingAssistantChat && !model.canReturnToConversation)
                Divider()
                Button("Focus Composer") { model.focusComposer() }
                    .keyboardShortcut("l")
                    .disabled(!model.canFocusComposer)
            }
        }
    }
}

struct RootView: View {
    @AppStorage("workspaceAppearance") private var appearance = WorkspaceAppearance.initial
    @Bindable var model: AppModel

    var body: some View {
        NavigationSplitView {
            Group {
                if model.showingSettings {
                    SettingsSidebar(model: model)
                } else {
                    SidebarView(model: model)
                }
            }
            .navigationSplitViewColumnWidth(min: 220, ideal: 260, max: 320)
        } detail: {
            ContentColumn(model: model)
                .inspector(isPresented: Binding(
                    get: { !model.showingSettings && !model.showingAssistantChat && model.isInspectorShown },
                    set: { if !model.showingSettings && !model.showingAssistantChat { model.isInspectorShown = $0 } }
                )) {
                    InspectorView(model: model)
                        .inspectorColumnWidth(min: 240, ideal: 300, max: 460)
                }
        }
        .preferredColorScheme(appearance.scheme)
        .modifier(WindowChrome(model: model))
        .fileImporter(isPresented: $model.isAddingProject, allowedContentTypes: [.folder]) { result in
            if case .success(let url) = result { model.addProject(url) }
        }
        .task { await model.agentChats.reload(executable: model.callosum).value }
        .task { await model.reloadAssistantChats().value }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.willTerminateNotification)) { _ in
            // Let the command record cancellation instead of orphaning it.
            // Only a local run, a child of this app, is stopped: hosted runs
            // belong to their host and continue; only following them ends.
            model.stopFollowUp()
            model.detachHostedRuns()
            model.assistants.stopTrigger()
            model.agentChats.stopAll()
            model.stopStandaloneChats()
        }
        .frame(minWidth: 760, minHeight: 520)
    }
}
