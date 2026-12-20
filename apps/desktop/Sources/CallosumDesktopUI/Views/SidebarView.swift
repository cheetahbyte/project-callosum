import CallosumKit
import SwiftUI

private enum SidebarItem: Hashable {
    case project(String)
    case checkout(String)
    case conversation(String)
    case newConversation
}

/// Projects with their checkouts, then the selected checkout's conversations
/// grouped by day. Arrow keys move through all of them.
struct SidebarView: View {
    let model: AppModel

    private var selection: Binding<SidebarItem?> {
        Binding {
            switch model.detail {
            case .conversation(let id): return .conversation(id)
            case .newConversation: return .newConversation
            default: break
            }
            if let checkout = model.selectedCheckout { return .checkout(checkout.path) }
            return model.selectedProject.map(SidebarItem.project)
        } set: { item in
            switch item {
            case .project(let path):
                if path != model.selectedProject { model.selectProject(path) }
            case .checkout(let path):
                guard let checkout = model.checkouts.value?.first(where: { $0.path == path }) else { return }
                // Reselecting the checkout row closes what is open in it.
                model.selectCheckout(checkout)
            case .conversation(let id): model.openConversation(id)
            case .newConversation: model.newConversation()
            case nil: break
            }
        }
    }

    var body: some View {
        List(selection: selection) {
            Section("Projects") {
                ForEach(model.projects, id: \.self) { path in
                    Label((path as NSString).lastPathComponent, systemImage: path == model.selectedProject ? "folder.fill" : "folder")
                        .lineLimit(1)
                        .help(path)
                        .tag(SidebarItem.project(path))
                        .contextMenu {
                            Button("Remove Project") { model.removeProject(path) }
                        }
                    if path == model.selectedProject {
                        checkouts
                        newCheckoutSlot
                    }
                }
            }
            if model.selectedCheckout != nil { recents }
        }
        .listStyle(.sidebar)
        .overlay {
            if model.projects.isEmpty {
                ContentUnavailableView {
                    Label("No Projects", systemImage: "folder.badge.plus")
                } description: {
                    Text("Add a directory to see its checkouts and conversations.")
                } actions: {
                    Button("Add Project\u{2026}") { model.isAddingProject = true }
                }
            }
        }
        .safeAreaInset(edge: .top, spacing: 0) { AgentHeader(model: model) }
        .safeAreaInset(edge: .bottom, spacing: 0) { footer }
    }

    @ViewBuilder private var checkouts: some View {
        switch model.checkouts {
        case .idle, .loading:
            HStack(spacing: 6) {
                ProgressView().controlSize(.mini)
                Text("Loading checkouts\u{2026}").foregroundStyle(.secondary)
            }
            .padding(.leading, 18)
            .selectionDisabled()
        case .failed(let message):
            Text(message).foregroundStyle(.secondary).padding(.leading, 18).selectionDisabled()
        case .loaded(let list):
            ForEach(list) { checkout in
                CheckoutRow(checkout: checkout, isSelected: checkout.path == model.selectedCheckout?.path)
                    .padding(.leading, 18)
                    .tag(SidebarItem.checkout(checkout.path))
                    .selectionDisabled(!checkout.isUsable)
            }
        }
    }

    /// Reserved for the New Checkout action, directly below the selected
    /// project's checkouts. Empty until the worktree change binds it here
    /// (integration: `NewWorkspaceButton(model: model)`, indented like a
    /// checkout row with `.padding(.leading, 18)` and `.selectionDisabled()`).
    @ViewBuilder private var newCheckoutSlot: some View {
        EmptyView()
    }

    @ViewBuilder private var recents: some View {
        if model.callosum == nil {
            Section("Conversations") {
                Text("callosum was not found.").foregroundStyle(.secondary).selectionDisabled()
                SettingsLink { Text("Open Settings\u{2026}") }.buttonStyle(.link).selectionDisabled()
            }
        } else {
            if showsNewConversationRow {
                Section {
                    Label {
                        Text("New Conversation").lineLimit(1)
                    } icon: {
                        Image(systemName: "square.and.pencil")
                    }
                    .badge(model.hasDraft(nil) ? Text("draft") : nil)
                    .tag(SidebarItem.newConversation)
                }
            }
            switch model.conversations {
            case .idle, .loading:
                Section("Conversations") {
                    HStack(spacing: 6) {
                        ProgressView().controlSize(.mini)
                        Text("Loading\u{2026}").foregroundStyle(.secondary)
                    }
                    .selectionDisabled()
                }
            case .failed(let message):
                Section("Conversations") {
                    Text(message).font(.caption).foregroundStyle(.secondary).lineLimit(4).selectionDisabled()
                    Button("Try Again") { model.reloadConversations() }.buttonStyle(.link).selectionDisabled()
                }
            case .loaded(let list) where list.isEmpty:
                Section("Conversations") {
                    Text("No saved conversations in this checkout.").foregroundStyle(.secondary).selectionDisabled()
                }
            case .loaded:
                ForEach(model.recentGroups, id: \.title) { group in
                    Section(group.title) {
                        ForEach(group.conversations) { conversation in
                            ConversationRow(model: model, conversation: conversation)
                                .tag(SidebarItem.conversation(conversation.id))
                        }
                    }
                }
            }
        }
    }

    /// The new-conversation composer is listed while open, holding a draft or
    /// starting a conversation in this checkout.
    private var showsNewConversationRow: Bool {
        if model.detail == .newConversation || model.hasDraft(nil) { return true }
        guard let session = model.followUp else { return false }
        return session.isStart && session.isRunning && session.checkout == model.selectedCheckout?.path
    }

    private var footer: some View {
        HStack(spacing: 2) {
            Button { model.isAddingProject = true } label: {
                Image(systemName: "plus").frame(width: 24, height: 24)
            }
            .accessibilityLabel("Add Project")
            .help("Add Project (\u{2318}O)")
            Button {
                if let project = model.selectedProject { model.removeProject(project) }
            } label: {
                Image(systemName: "minus").frame(width: 24, height: 24)
            }
            .accessibilityLabel("Remove Project")
            .help("Remove the selected project from the list")
            .disabled(model.selectedProject == nil)
            // Integration point for the worktree change's bottom-bar
            // NewWorkspaceButton(model: model), after minus.
            Spacer()
            SettingsLink {
                Image(systemName: "gearshape").frame(width: 24, height: 24)
            }
            .accessibilityLabel("Settings")
            .help("Settings (\u{2318},)")
        }
        .buttonStyle(.borderless)
        .padding(6)
    }
}

/// Who answers here, the checkout it works in, and a new conversation.
private struct AgentHeader: View {
    let model: AppModel

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: "point.3.connected.trianglepath.dotted")
                .font(.title3)
                .foregroundStyle(.secondary)
                .frame(width: 26, height: 26)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 0) {
                Text("Callosum").font(.headline)
                Text(status)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .truncationMode(.middle)
            }
            .help(model.selectedCheckout?.path ?? "")
            Spacer(minLength: 4)
            Button { model.newConversation() } label: {
                Image(systemName: "square.and.pencil").frame(width: 24, height: 24)
            }
            .buttonStyle(.borderless)
            .accessibilityLabel("New Conversation")
            .help("New Conversation (\u{2318}N)")
            .disabled(model.selectedCheckout == nil)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
    }

    private var status: String {
        if model.callosum == nil { return "callosum not found" }
        if let session = model.followUp, session.isRunning { return "Working in \((session.checkout as NSString).lastPathComponent)" }
        if let checkout = model.selectedCheckout { return checkout.branch ?? checkout.name }
        return "No checkout selected"
    }
}

private struct CheckoutRow: View {
    let checkout: Checkout
    let isSelected: Bool

    var body: some View {
        HStack(spacing: 6) {
            Image(systemName: "arrow.triangle.branch")
                .foregroundStyle(.secondary)
                .imageScale(.small)
            Text(checkout.branch ?? (checkout.isDetached ? "detached \(checkout.shortHead ?? "")" : checkout.name))
                .fontWeight(isSelected ? .semibold : .regular)
                .lineLimit(1)
                .truncationMode(.middle)
            Spacer(minLength: 2)
            if checkout.isBare { Badge(text: "bare") }
            if checkout.isPrunable { Badge(text: "prunable") }
            if checkout.isLocked { Image(systemName: "lock").imageScale(.small).foregroundStyle(.secondary).accessibilityLabel("locked") }
        }
        .help("\(checkout.path)\(checkout.shortHead.map { " @ \($0)" } ?? "")")
        .opacity(checkout.isUsable ? 1 : 0.6)
    }
}

private struct ConversationRow: View {
    let model: AppModel
    let conversation: ConversationSummary

    private var isRunning: Bool {
        guard let session = model.followUp, session.isRunning else { return false }
        return session.conversationID == conversation.id && session.checkout == model.selectedCheckout?.path
    }

    var body: some View {
        HStack(spacing: 6) {
            Text(model.title(of: conversation.id))
                .font(model.titles[conversation.id] == nil ? .body.monospaced() : .body)
                .lineLimit(1)
                .truncationMode(model.titles[conversation.id] == nil ? .middle : .tail)
            Spacer(minLength: 4)
            if isRunning {
                ProgressView().controlSize(.mini).accessibilityLabel("running")
            } else if model.hasDraft(conversation.id) {
                Image(systemName: "pencil").imageScale(.small).foregroundStyle(.secondary).accessibilityLabel("unsent draft")
            } else if conversation.state != "completed" {
                Text(conversation.state).font(.caption).foregroundStyle(.secondary).lineLimit(1)
            }
            Text(conversation.updated, format: .relative(presentation: .numeric, unitsStyle: .narrow))
                .font(.caption)
                .foregroundStyle(.tertiary)
                .monospacedDigit()
                .lineLimit(1)
        }
        .help("\(conversation.id) \u{00B7} \(conversation.state) \u{00B7} \(conversation.updated.formatted(date: .abbreviated, time: .shortened))")
    }
}
