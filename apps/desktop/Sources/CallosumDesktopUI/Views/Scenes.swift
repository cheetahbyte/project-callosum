import AppKit
import SwiftUI

/// The app's window, settings and menu commands.
public struct CallosumScenes: Scene {
    let model: AppModel
    @State private var state: MenuState
    @Environment(\.openWindow) private var openWindow

    public init(model: AppModel) {
        self.model = model
        _state = State(initialValue: MenuState(model))
    }

    public var body: some Scene {
        // Not in the window's view: it may never have been opened. Not observed, so this is no update.
        let _ = model.openMainWindow = { [openWindow] in openWindow(id: "main") }
        Window("Callosum", id: "main") {
            RootView(model: model)
                .task { await settle({ MenuState(model) }, into: $state) }
        }
        .defaultSize(width: 1120, height: 740)
        .windowToolbarStyle(.unified)
        .defaultLaunchBehavior(MenuBarItem.startsHere ? .suppressed : .presented)
        .restorationBehavior(MenuBarItem.startsHere ? .disabled : .automatic)
        .commands {
            SidebarCommands()
            CommandGroup(replacing: .appSettings) {
                Button("Settings…") { model.settingsPage = .general }
                    .keyboardShortcut(",")
            }
            CommandGroup(after: .newItem) {
                Button("New Conversation") { model.newConversation() }
                    .keyboardShortcut("n")
                    .disabled(!state.hasCheckout)
                Button("Add Project\u{2026}") { model.isAddingProject = true }
                    .keyboardShortcut("o")
            }
            CommandGroup(after: .sidebar) {
                Button(state.inspectorShown ? "Hide Inspector" : "Show Inspector") { model.isInspectorShown.toggle() }
                    .keyboardShortcut("i", modifiers: [.command, .option])
                    .disabled(state.showsSettings || state.showsAssistantChat)
                Button("Review Changes") {
                    model.inspectorTab = .review
                    model.isInspectorShown = true
                }
                .keyboardShortcut("r", modifiers: [.command, .shift])
                .disabled(!state.hasCheckoutPane)
                Button("Show Activity") {
                    model.inspectorTab = .activity
                    model.isInspectorShown = true
                }
                .keyboardShortcut("a", modifiers: [.command, .shift])
                .disabled(!state.hasCheckoutPane)
                Button("Show Inbox") {
                    model.inspectorTab = .inbox
                    model.isInspectorShown = true
                }
                .keyboardShortcut("i", modifiers: [.command, .shift])
                .disabled(!state.hasCheckoutPane)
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
                    .disabled(!state.hasThreads)
                Button("Next Conversation") { model.openAdjacentConversation(1) }
                    .keyboardShortcut(.downArrow, modifiers: [.command, .option])
                    .disabled(!state.hasThreads)
                Button(state.showsSettings ? "Back" : !state.showsAssistantChat ? "Back to Conversation" : "Back to Projects") {
                    if model.showingSettings { model.settingsPage = nil }
                    else if model.showingAssistantChat { model.closeAssistantChat() }
                    else { model.returnToConversation() }
                }
                .keyboardShortcut("[")
                .disabled(!state.canGoBack)
                Divider()
                Button("Focus Composer") { model.focusComposer() }
                    .keyboardShortcut("l")
                    .disabled(!state.canFocusComposer)
            }
        }
    }
}

/// What the menu commands show. Kept apart from the model because every value a
/// command reads re-evaluates the whole scene and main menu.
private struct MenuState: Equatable, Sendable {
    let showsSettings: Bool
    let showsAssistantChat: Bool
    let inspectorShown: Bool
    let hasCheckout: Bool
    let hasThreads: Bool
    let canReturn: Bool
    let canFocusComposer: Bool

    var hasCheckoutPane: Bool { hasCheckout && !showsSettings && !showsAssistantChat }
    var canGoBack: Bool { showsSettings || showsAssistantChat || canReturn }

    @MainActor init(_ model: AppModel) {
        showsSettings = model.showingSettings
        showsAssistantChat = model.showingAssistantChat
        inspectorShown = model.isInspectorShown
        hasCheckout = model.selectedCheckout != nil
        hasThreads = model.projectThreads.value?.isEmpty == false
        canReturn = model.canReturnToConversation
        canFocusComposer = model.canFocusComposer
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
                    IsolatedView(content: SidebarView(model: model))
                        .ignoresSafeArea(.container, edges: .top)
                }
            }
            .background(Color(nsColor: .windowBackgroundColor).opacity(0.7).ignoresSafeArea())
            .navigationSplitViewColumnWidth(min: 220, ideal: 244, max: 280)
        } detail: {
            ConversationOverviewScope(model: model) {
                ContentColumn(model: model).modifier(InspectorToggle(model: model))
            }
            .inspector(isPresented: Binding(
                get: { !model.showingSettings && !model.showingAssistantChat && model.isInspectorShown },
                set: { if !model.showingSettings && !model.showingAssistantChat { model.isInspectorShown = $0 } }
            )) {
                InspectorView(model: model)
                    .inspectorColumnWidth(min: 240, ideal: 300, max: 460)
            }
        }
        .containerBackground(for: .window) { WindowBackdrop() }
        .toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
        .preferredColorScheme(appearance.scheme)
        .modifier(WindowChrome(model: model))
        .modifier(UserQuestions(executable: model.callosum))
        .modifier(TracksActiveWindow(model: model))
        .fileImporter(isPresented: $model.isAddingProject, allowedContentTypes: [.folder]) { result in
            if case .success(let url) = result { model.addProject(url) }
        }
        // Here rather than in the sidebar, which can be hidden: the welcome page shows the result.
        .task(id: model.projects + [model.callosum?.path ?? ""]) { model.prefetchProjects() }
        .task { await model.agentChats.reload(executable: model.callosum).value }
        .task { await model.reloadAssistantChats().value }
        .frame(minWidth: 760, minHeight: 520)
    }
}
