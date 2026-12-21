import SwiftUI

struct WindowChrome: ViewModifier {
    let model: AppModel
    @State private var showsHostStatus = false

    func body(content: Content) -> some View {
        content
            .toolbar {
                if model.showingSettings {
                    ToolbarItem(placement: .navigation) {
                        Button { model.settingsPage = nil } label: {
                            Label("Back", systemImage: "chevron.backward")
                        }
                        .help("Back (⌘[)")
                    }
                } else if model.showingAssistantChat {
                    ToolbarItem(placement: .navigation) {
                        Button { model.closeAssistantChat() } label: {
                            Label("Back to Projects", systemImage: "chevron.backward")
                        }
                        .help("Back to Projects (⌘[)")
                    }
                    if let name = model.standaloneChat.flatMap({ $0.isActive == true ? $0.assistant.name : nil })
                        ?? model.agentChats.selected?.entry.name {
                        ToolbarItem(placement: .primaryAction) {
                            Button { model.showAssistants(name) } label: {
                                Label("Configure Assistant", systemImage: "gearshape")
                            }
                            .help("Configure \(name)")
                        }
                    }
                } else if model.canReturnToConversation {
                    ToolbarItem(placement: .navigation) {
                        Button { model.returnToConversation() } label: {
                            Label("Back to Conversation", systemImage: "chevron.backward")
                        }
                        .help("Back to Conversation (⌘[)")
                    }
                }
                if !model.showingSettings && !model.showingAssistantChat {
                    projectToolbar
                }
            }
            .alert("Host Status", isPresented: $showsHostStatus) {
                Button("Check Again") { model.refreshHost() }
                Button("Done", role: .cancel) {}
            } message: {
                Text(hostStatus)
            }
    }

    @ToolbarContentBuilder private var projectToolbar: some ToolbarContent {
        if model.selectedProject != nil {
            ToolbarItem(placement: .primaryAction) {
                CheckoutMenu(model: model)
            }
        }
        ToolbarItem(placement: .primaryAction) {
            Menu {
                Button("Refresh Project", systemImage: "arrow.clockwise") { model.refresh() }
                    .disabled(model.selectedProject == nil)
                Divider()
                Button("Host Status…", systemImage: "server.rack") { showsHostStatus = true }
                    .disabled(model.selectedCheckout == nil)
            } label: {
                Label("More Actions", systemImage: "ellipsis.circle")
            }
            .menuIndicator(.hidden)
            .accessibilityLabel("More Actions")
            .help("More Actions")
        }
        ToolbarSpacer(.fixed, placement: .primaryAction)
        ToolbarItem(placement: .primaryAction) {
            Button { model.isInspectorShown.toggle() } label: {
                Label(model.isInspectorShown ? "Hide Inspector" : "Show Inspector", systemImage: "sidebar.trailing")
            }
            .accessibilityValue(model.isInspectorShown ? "Shown" : "Hidden")
            .help("Review, activity and inbox (⌥⌘I)")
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
            "Could not reach the host. New work runs locally.\n\n\(message)"
        case .unavailable, .unknown:
            "New work runs locally and ends when you quit Callosum."
        }
    }
}
