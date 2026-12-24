import SwiftUI

struct WindowChrome: ViewModifier {
    let model: AppModel

    func body(content: Content) -> some View {
        Settled(value: { ToolbarState(model) }) { state in
            content.modifier(WindowToolbar(model: model, state: state))
        }
    }
}

/// What decides which toolbar items exist, so that other navigation leaves the toolbar alone.
private struct ToolbarState: Equatable {
    let showsSettings: Bool
    let showsAssistantChat: Bool
    let assistant: String?
    let canReturn: Bool
    let hasProject: Bool

    @MainActor init(_ model: AppModel) {
        showsSettings = model.showingSettings
        showsAssistantChat = model.showingAssistantChat
        assistant = model.standaloneChat.flatMap { $0.host == nil && $0.isActive == true ? $0.assistant.name : nil }
            ?? model.agentChats.selected?.entry.name
        canReturn = model.canReturnToConversation
        hasProject = model.selectedProject != nil
    }
}

private struct WindowToolbar: ViewModifier {
    let model: AppModel
    let state: ToolbarState

    func body(content: Content) -> some View {
        content
            .toolbar {
                if state.showsSettings {
                    ToolbarItem(placement: .navigation) {
                        Button { model.settingsPage = nil } label: {
                            Label("Back", systemImage: "chevron.backward")
                        }
                        .help("Back (⌘[)")
                    }
                } else if state.showsAssistantChat {
                    ToolbarItem(placement: .navigation) {
                        Button { model.closeAssistantChat() } label: {
                            Label("Back to Projects", systemImage: "chevron.backward")
                        }
                        .help("Back to Projects (⌘[)")
                    }
                    if let name = state.assistant {
                        ToolbarItem(placement: .primaryAction) {
                            Button { model.showAssistants(name) } label: {
                                Label("Configure Assistant", systemImage: "gearshape")
                            }
                            .help("Configure \(name)")
                        }
                    }
                } else if state.canReturn {
                    ToolbarItem(placement: .navigation) {
                        Button { model.returnToConversation() } label: {
                            Label("Back to Conversation", systemImage: "chevron.backward")
                        }
                        .help("Back to Conversation (⌘[)")
                    }
                }
                if !state.showsSettings && !state.showsAssistantChat {
                    projectToolbar
                }
            }
    }

    @ToolbarContentBuilder private var projectToolbar: some ToolbarContent {
        if state.hasProject {
            ToolbarItem(placement: .navigation) { CheckoutButton(model: model) }
            .sharedBackgroundVisibility(.hidden)
        }
    }
}

/// The checkout menu ahead of the window title.
private struct CheckoutButton: View {
    let model: AppModel
    @State private var showsHostStatus = false

    var body: some View {
        CheckoutMenu(model: model) { showsHostStatus = true }
            .buttonStyle(.glass)
            .buttonBorderShape(.circle)
            .controlSize(.large)
            .padding(.leading, 8)
            .alert("Host Status", isPresented: $showsHostStatus) {
                Button("Check Again") { model.refreshHost() }
                Button("Done", role: .cancel) {}
            } message: {
                Text(hostStatus)
            }
    }

    private var hostStatus: String {
        switch model.hostAvailability {
        case .available where model.hostListFailure != nil:
            "New work runs on the host, but its active runs could not be listed.\n\n\(model.hostListFailure ?? "")"
        case .available:
            "Work runs on this checkout’s host and continues if you quit Callosum."
        case .checking:
            "Checking for this checkout’s host…"
        case .failed(let message):
            "Could not reach the host.\n\n\(message)"
        case .unavailable, .unknown:
            "New messages require a running host."
        }
    }
}

/// Attached inside the detail column so that it follows the other items, above its pane.
struct InspectorToggle: ViewModifier {
    let model: AppModel

    func body(content: Content) -> some View {
        content.toolbar {
            if !model.showingSettings && !model.showingAssistantChat,
               model.selectedProject != nil || model.isInspectorShown {
                ToolbarItem(placement: .primaryAction) {
                    Button { model.isInspectorShown.toggle() } label: {
                        Label(model.isInspectorShown ? "Hide Inspector" : "Show Inspector", systemImage: "sidebar.trailing")
                    }
                    .accessibilityValue(model.isInspectorShown ? "Shown" : "Hidden")
                    .help("Review, activity and inbox (⌥⌘I)")
                }
            }
        }
    }
}
