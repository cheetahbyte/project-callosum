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
                    .disabled(model.agentChats.selected != nil)
                Button("Review Changes") {
                    model.inspectorTab = .review
                    model.isInspectorShown = true
                }
                .keyboardShortcut("r", modifiers: [.command, .shift])
                .disabled(model.selectedCheckout == nil || model.agentChats.selected != nil)
                Button("Show Activity") {
                    model.inspectorTab = .activity
                    model.isInspectorShown = true
                }
                .keyboardShortcut("a", modifiers: [.command, .shift])
                .disabled(model.selectedCheckout == nil || model.agentChats.selected != nil)
                Button("Show Inbox") {
                    model.inspectorTab = .inbox
                    model.isInspectorShown = true
                }
                .keyboardShortcut("i", modifiers: [.command, .shift])
                .disabled(model.selectedCheckout == nil || model.agentChats.selected != nil)
                Divider()
                Button("Refresh") { model.refresh() }
                    .keyboardShortcut("r")
            }
            CommandMenu("Go") {
                Button("Assistants") { model.showAssistants() }
                Divider()
                Button("Previous Conversation") { model.openAdjacentConversation(-1) }
                    .keyboardShortcut(.upArrow, modifiers: [.command, .option])
                    .disabled(model.projectThreads.value?.isEmpty != false)
                Button("Next Conversation") { model.openAdjacentConversation(1) }
                    .keyboardShortcut(.downArrow, modifiers: [.command, .option])
                    .disabled(model.projectThreads.value?.isEmpty != false)
                Button(model.agentChats.selected == nil ? "Back to Conversation" : "Back to Projects") {
                    if model.assistants.isPresented { model.assistants.isPresented = false }
                    else if model.agentChats.selected != nil { model.agentChats.close() }
                    else { model.returnToConversation() }
                }
                .keyboardShortcut("[")
                .disabled(!model.assistants.isPresented && model.agentChats.selected == nil && !model.canReturnToConversation)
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
    @AppStorage("darkWorkspace") private var darkWorkspace = true
    @Bindable var model: AppModel

    var body: some View {
        NavigationSplitView {
            SidebarView(model: model)
                .scrollContentBackground(.hidden)
                .navigationSplitViewColumnWidth(min: 220, ideal: 260, max: 320)
        } detail: {
            ContentColumn(model: model)
                .inspector(isPresented: Binding(
                    get: { !model.assistants.isPresented && model.agentChats.selected == nil && model.isInspectorShown },
                    set: { if model.agentChats.selected == nil { model.isInspectorShown = $0 } }
                )) {
                    InspectorView(model: model)
                        .inspectorColumnWidth(min: 240, ideal: 300, max: 460)
                }
        }
        .containerBackground(.clear, for: .window)
        .background { WindowSurface().ignoresSafeArea() }
        .preferredColorScheme(darkWorkspace ? .dark : nil)
        .toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
        .modifier(WindowChrome(model: model))
        .fileImporter(isPresented: $model.isAddingProject, allowedContentTypes: [.folder]) { result in
            if case .success(let url) = result { model.addProject(url) }
        }
        .task { await model.agentChats.reload(executable: model.callosum).value }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.willTerminateNotification)) { _ in
            // Let the command record cancellation instead of orphaning it.
            // Only a local run, a child of this app, is stopped: hosted runs
            // belong to their host and continue; only following them ends.
            model.stopFollowUp()
            model.detachHostedRuns()
            model.assistants.stopTrigger()
            model.agentChats.stopAll()
        }
        .frame(minWidth: 760, minHeight: 520)
    }
}
