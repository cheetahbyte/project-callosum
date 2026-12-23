import CallosumKit
import SwiftUI

/// Projects own chats. A thread carries its checkout; Git never needs its own row.
struct SidebarView: View {
    let model: AppModel
    @AppStorage("sidebarProjectsExpanded") private var projectsExpanded = true
    @State private var folderCollapsed = false
    @State private var usage = SidebarUsage()

    private var currentChat: String? {
        guard !model.showingSettings, !model.showingAssistantChat else { return nil }
        return switch model.detail {
        case .conversation(let id): id
        case .run, .file:
            if case .conversation(let id) = model.returnDetail { id } else { nil }
        default: nil
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text("Callosum")
                .font(.system(size: 19, weight: .bold))
                .accessibilityAddTraits(.isHeader)
                .padding(.leading, 19)
                .padding(.top, 10)
                .padding(.bottom, 8)

            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 3) {
                        sidebarAssistants
                        ForEach(model.personalHosts.hosts) { hostedAssistants($0) }
                        HStack(spacing: 0) {
                            sectionHeader("Projects", expanded: $projectsExpanded)
                            Button { model.isAddingProject = true } label: {
                                Image(systemName: "plus").frame(width: 24, height: 24).contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .foregroundStyle(.secondary)
                            .accessibilityLabel("Add Project")
                            .help("Add Project (⌘O)")
                            .padding(.trailing, 9)
                        }
                    .padding(.top, 10)
                        if projectsExpanded {
                            if model.projects.isEmpty {
                                VStack(alignment: .leading, spacing: 6) {
                                    Text("No projects yet").font(.callout.weight(.medium))
                                    Text("Add a project folder to see its chats.")
                                        .font(.caption).foregroundStyle(.secondary)
                                    Button("Add Project…") { model.isAddingProject = true }
                                        .font(.caption)
                                }
                                .padding(.horizontal, 9).padding(.vertical, 8)
                            }
                            ForEach(model.projects, id: \.self) { path in
                                let expanded = path == model.selectedProject && !folderCollapsed
                                projectRow(path, expanded: expanded)
                                if expanded { chats }
                            }
                        }
                    }
                    .padding(.top, 5)
                    .padding(.horizontal, 10)
                    .padding(.bottom, 12)
                }
                .onChange(of: model.selectedProject) { folderCollapsed = false }
                .onChange(of: currentChat) { _, id in
                    if let id { proxy.scrollTo(id) }
                }
                .onMoveCommand { direction in
                    switch direction {
                    case .up: model.openAdjacentConversation(-1)
                    case .down: model.openAdjacentConversation(1)
                    default: break
                    }
                }
            }
            let usageRows = usage.rows(for: model.sidebarUsageRoute)
            if !usageRows.isEmpty {
                SidebarUsageView(rows: usageRows)
            }
            Button { model.settingsPage = .general } label: {
                Label("Settings", systemImage: "gearshape")
            }
            .buttonStyle(NavigationRow(selected: model.showingSettings))
            .accessibilityAddTraits(model.showingSettings ? .isSelected : [])
            .help("Settings (⌘,)")
            .padding(10)
        }
        .onAppear { usage.setRoute(model.sidebarUsageRoute) }
        .onChange(of: model.sidebarUsageRoute) { _, route in
            usage.setRoute(route)
        }
        .onDisappear { usage.setRoute(nil) }
        .task(id: model.projectThreads.value?.map(\.id)) {
            model.prefetchTurns()
        }
    }

    @ViewBuilder private var sidebarAssistants: some View {
        if model.callosum == nil {
            note("Choose Callosum in Settings to load assistants.")
        } else {
            switch model.assistants.assistants {
            case .idle, .loading:
                note("Loading assistants…")
            case .failed(let reason):
                note("Couldn’t load assistants.").help(reason)
            case .loaded(let assistants) where assistants.isEmpty:
                Button("Create an Assistant…") { model.showAssistants() }
                    .buttonStyle(.link)
                    .font(.caption)
                    .padding(8)
            case .loaded(let assistants):
                ForEach(assistants) { assistant in
                    assistantRow(assistant, host: nil) { model.openStandaloneChat(assistant.id) }
                }
            }
        }
    }

    @ViewBuilder private func hostedAssistants(_ host: PersonalHost) -> some View {
        ForEach(host.assistants.value ?? []) { assistant in
            assistantRow(assistant, host: host.address) { model.openHostedChat(assistant.id, on: host) }
        }
        if let failure = host.failure {
            HStack(spacing: 6) {
                Text("Couldn’t reach \(model.personalHosts.title(of: host.address))").lineLimit(1).truncationMode(.middle).help(failure)
                Button("Try Again") { host.reload(executable: model.callosum) }.buttonStyle(.link)
            }
            .font(.caption).foregroundStyle(.secondary).padding(8)
        } else if host.assistants == .loading {
            note("Connecting to \(model.personalHosts.title(of: host.address))…")
        }
    }

    /// The host tells apart assistants that share a name or even an ID.
    private func assistantRow(_ assistant: Assistant, host: String?, open: @escaping () -> Void) -> some View {
        let shown = model.standaloneChat
        let hostTitle = host.map(model.personalHosts.title(of:))
        let selected = !model.showingSettings && shown?.assistant.id == assistant.id && shown?.host == host
        return Button(action: open) {
            HStack(spacing: 9) {
                AssistantAvatarView(avatar: assistant.avatar)
                    .frame(width: 18, height: 18)
                Text(assistant.name).lineLimit(1).truncationMode(.tail)
                Spacer(minLength: 0)
                if let hostTitle {
                    Text(verbatim: hostTitle).font(.caption).fontWeight(.regular).foregroundStyle(.secondary)
                        .lineLimit(1).truncationMode(.middle)
                }
                AssistantWorkingIndicator(model: model, id: assistant.id, host: host)
            }
        }
        .buttonStyle(NavigationRow(selected: selected))
        .accessibilityAddTraits(selected ? .isSelected : [])
        .help(hostTitle.map { "Chat with \(assistant.name) on \($0)" } ?? "Chat with \(assistant.name)")
    }

    private func sectionHeader(_ title: String, expanded: Binding<Bool>) -> some View {
        Button { expanded.wrappedValue.toggle() } label: {
            HStack(spacing: 6) {
                Text(title).accessibilityAddTraits(.isHeader)
                Spacer()
                Image(systemName: expanded.wrappedValue ? "chevron.down" : "chevron.right")
                    .font(.system(size: 9, weight: .semibold))
                    .frame(width: 16)
                    .accessibilityHidden(true)
            }
            .font(.subheadline.weight(.semibold))
            .foregroundStyle(.secondary)
            .padding(.horizontal, 9)
            .frame(minHeight: 30)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityValue(expanded.wrappedValue ? "Expanded" : "Collapsed")
        .accessibilityHint(expanded.wrappedValue ? "Collapse projects" : "Expand projects")
    }

    private func projectRow(_ path: String, expanded: Bool) -> some View {
        let selected = path == model.selectedProject
        let name = (path as NSString).lastPathComponent
        return HStack(spacing: 0) {
            Button {
                if selected { folderCollapsed.toggle() } else { model.selectProject(path) }
            } label: {
                HStack(spacing: 9) {
                    Image(systemName: selected ? "folder.fill" : "folder")
                        .foregroundStyle(Color.accentColor).frame(width: 18)
                    Text(name).font(.body.weight(selected ? .semibold : .regular)).lineLimit(1)
                    Spacer(minLength: 0)
                    // Open, the working chat itself shows it.
                    if !expanded, model.isWorking(project: path) { WorkingIndicator() }
                    Image(systemName: expanded ? "chevron.down" : "chevron.forward")
                        .font(.system(size: 9, weight: .semibold))
                        .foregroundStyle(.secondary)
                        .frame(width: 16)
                        .accessibilityHidden(true)
                }
            }
            .buttonStyle(NavigationRow(selected: false))
            .accessibilityAddTraits(selected ? .isSelected : [])
            .accessibilityValue(expanded ? "Expanded" : "Collapsed")
            .help(path)
            .contextMenu { Button("Remove Project") { model.removeProject(path) } }

            Button {
                folderCollapsed = false
                if selected { model.newConversation() } else { model.selectProject(path) }
            } label: {
                Image(systemName: "plus").frame(width: 24, height: 24).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .foregroundStyle(.secondary)
            .disabled(selected && model.selectedCheckout == nil)
            .accessibilityLabel("New Chat in \(name)")
            .help("New Chat in \(name)")
            .padding(.trailing, 9)
        }
    }

    private var chats: some View {
        LazyVStack(alignment: .leading, spacing: 3) {
            if model.callosum == nil {
                note("Chat history unavailable.").help("Choose Callosum in Settings.")
            } else {
                switch model.projectThreads {
                case .idle: EmptyView()
                case .loading: note("Loading chats…")
                case .failed(let reason): note("Couldn’t load chats.").help(reason)
                case .loaded(let threads):
                    if threads.isEmpty {
                        note("No chats yet. Start a new chat to begin.")
                    }
                    ForEach(threads) { thread in
                        let selected = currentChat == thread.id
                        ThreadRow(model: model, thread: thread, selected: selected)
                            .id(thread.id)
                    }
                }
            }
        }
        .padding(.leading, 18)
        .padding(.bottom, 5)
    }

    private func note(_ text: String) -> some View {
        Text(text).font(.caption).foregroundStyle(.secondary).padding(8)
    }
}

/// Holds only comparable values, so a new selection re-renders just the rows it changes.
private struct ThreadRow: View {
    let model: AppModel
    let thread: ProjectThread
    let selected: Bool

    var body: some View {
        Button { _ = model.openThread(thread) } label: {
            ChatLabel(title: thread.title, icon: selected ? "bubble.left.fill" : "bubble.left", selected: selected,
                      working: model.isWorking(conversation: thread.id))
        }
        .buttonStyle(NavigationRow(selected: selected))
        .accessibilityAddTraits(selected ? .isSelected : [])
        .help(thread.title)
        .contextMenu {
            Button("Open Chat") { model.openThread(thread) }
            if model.canStopReply(in: thread) {
                Button("Stop Reply") { model.stopReply(in: thread) }
            }
        }
    }
}

private struct ChatLabel: View {
    let title: String
    let icon: String
    let selected: Bool
    let working: Bool

    var body: some View {
        HStack(spacing: 9) {
            if working {
                WorkingIndicator()
            } else {
                Image(systemName: icon)
                    .foregroundStyle(selected ? Color.accentColor : Color.secondary)
                    .frame(width: 16)
            }
            Text(title).lineLimit(1).truncationMode(.tail)
        }
    }
}

struct NavigationRow: ButtonStyle {
    let selected: Bool
    @Environment(\.appearsActive) private var active
    @Environment(\.colorSchemeContrast) private var contrast

    func makeBody(configuration: Configuration) -> some View {
        let tint = active ? Color.accentColor : Color.primary
        configuration.label
            .fontWeight(selected ? .semibold : nil)
            .foregroundStyle(.primary)
            .padding(.horizontal, 9)
            .frame(maxWidth: .infinity, minHeight: 32, alignment: .leading)
            .background(selected ? tint.opacity(configuration.isPressed || contrast == .increased ? 0.25 : 0.15) :
                        Color.primary.opacity(configuration.isPressed ? 0.14 : 0),
                        in: RoundedRectangle(cornerRadius: 8))
            .contentShape(Rectangle())
    }
}
