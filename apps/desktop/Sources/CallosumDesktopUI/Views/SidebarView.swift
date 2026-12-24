import CallosumKit
import SwiftUI

/// Projects own chats. A thread carries its checkout; Git never needs its own row.
struct SidebarView: View {
    let model: AppModel
    @AppStorage("sidebarProjectsExpanded") private var projectsExpanded = true
    @State private var folderCollapsed = false
    @State private var usage = SidebarUsage()
    @State private var showsAllChats = false
    /// Opened from the recent chats, so the list stays where the user clicked.
    @State private var openedRecent: String?
    private static let shownChats = 6
    private static let shownRecents = 20
    @State private var hoveredProject: String?
    @State private var hoversProjects = false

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
            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 2) {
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
                        recents
                    }
                    .padding(.top, 5)
                    .padding(.horizontal, 8)
                    .padding(.bottom, 12)
                }
                .onChange(of: model.selectedProject) {
                    folderCollapsed = false
                    showsAllChats = false
                }
                .onChange(of: currentChat) { _, id in
                    if let id, id != openedRecent { proxy.scrollTo(id) }
                    openedRecent = nil
                }
                .onMoveCommand { direction in
                    switch direction {
                    case .up: model.openAdjacentConversation(-1)
                    case .down: model.openAdjacentConversation(1)
                    default: break
                    }
                }
            }
            Button { model.settingsPage = .general } label: {
                Label("Settings", systemImage: "gearshape")
            }
            .buttonStyle(NavigationRow(selected: model.showingSettings))
            .accessibilityAddTraits(model.showingSettings ? .isSelected : [])
            .help("Settings (⌘,)")
            .padding(8)
            let usageRows = usage.rows(for: model.sidebarUsageRoute)
            if !usageRows.isEmpty {
                SidebarUsageView(rows: usageRows)
            }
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
            HStack(spacing: 10) {
                AssistantAvatarView(avatar: assistant.avatar)
                    .frame(width: avatarSize, height: avatarSize)
                Text(assistant.name).font(.system(size: 14, weight: .semibold)).lineLimit(1).truncationMode(.tail)
                Spacer(minLength: 0)
                if let hostTitle {
                    Text(verbatim: hostTitle).font(.caption).fontWeight(.regular).foregroundStyle(.secondary)
                        .lineLimit(1).truncationMode(.middle)
                }
                AssistantWorkingIndicator(model: model, id: assistant.id, host: host)
            }
        }
        .buttonStyle(NavigationRow(selected: selected, height: avatarSize + 10))
        .accessibilityAddTraits(selected ? .isSelected : [])
        .help(hostTitle.map { "Chat with \(assistant.name) on \($0)" } ?? "Chat with \(assistant.name)")
    }

    /// A single assistant leads the sidebar; several share its space.
    private var avatarSize: CGFloat {
        let count = (model.assistants.assistants.value?.count ?? 0)
            + model.personalHosts.hosts.reduce(0) { $0 + ($1.assistants.value?.count ?? 0) }
        return count > 1 ? 24 : 34
    }

    /// The latest chats of every project, whether or not its folder is open.
    @ViewBuilder private var recents: some View {
        let chats = model.recentThreads(limit: Self.shownRecents)
        ForEach(RecentGroup.group(chats, updated: \.thread.updated, now: .now, calendar: .current), id: \.title) { group in
            Text(group.title)
                .font(.system(size: 12, weight: .medium))
                .foregroundStyle(.secondary)
                .accessibilityAddTraits(.isHeader)
                .padding(.leading, 7)
                .frame(minHeight: 30, alignment: .bottomLeading)
                .padding(.top, 6)
                .padding(.bottom, 2)
            ForEach(group.items) { recent in
                let selected = currentChat == recent.id
                Button {
                    if !selected { openedRecent = recent.id }
                    model.openRecentThread(recent)
                } label: {
                    ChatLabel(title: recent.thread.title, icon: selected ? "bubble.left.fill" : "bubble.left",
                              selected: selected, working: model.isWorking(conversation: recent.id))
                }
                .buttonStyle(NavigationRow(selected: selected))
                .accessibilityAddTraits(selected ? .isSelected : [])
                .help("\(recent.thread.title) — \((recent.project as NSString).lastPathComponent)")
                .id("recent-\(recent.id)")
            }
        }
    }

    private func sectionHeader(_ title: String, expanded: Binding<Bool>) -> some View {
        Button { expanded.wrappedValue.toggle() } label: {
            HStack(spacing: 6) {
                Text(title).accessibilityAddTraits(.isHeader)
                Spacer()
                Image(systemName: expanded.wrappedValue ? "chevron.down" : "chevron.right")
                    .font(.system(size: 9, weight: .semibold))
                    .frame(width: 16)
                    .opacity(hoversProjects || !expanded.wrappedValue ? 1 : 0)
                    .accessibilityHidden(true)
            }
            .font(.system(size: 12, weight: .medium))
            .foregroundStyle(.secondary)
            .padding(.horizontal, 7)
            .frame(minHeight: 30)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hoversProjects = $0 }
        .accessibilityValue(expanded.wrappedValue ? "Expanded" : "Collapsed")
        .accessibilityHint(expanded.wrappedValue ? "Collapse projects" : "Expand projects")
    }

    private func projectRow(_ path: String, expanded: Bool) -> some View {
        let selected = path == model.selectedProject
        let name = (path as NSString).lastPathComponent
        let count = model.threads(of: path).count
        let hovered = hoveredProject == path
        let newChat = {
            folderCollapsed = false
            if selected { model.newConversation() } else { model.selectProject(path) }
        }
        return ZStack(alignment: .trailing) {
            Button {
                if selected { folderCollapsed.toggle() } else { model.selectProject(path) }
            } label: {
                HStack(spacing: 9) {
                    Image(systemName: "folder.fill")
                        .foregroundStyle(folderColor(path)).frame(width: 18)
                    Text(name).lineLimit(1)
                    Spacer(minLength: 0)
                    // Open, the working chat itself shows it.
                    if !expanded, model.isWorking(project: path) { WorkingIndicator() }
                    if count > 0 {
                        Text(count, format: .number).font(.system(size: 12)).monospacedDigit()
                            .foregroundStyle(.secondary)
                            .opacity(hovered ? 0 : 1)
                            .accessibilityLabel("\(count) chats")
                    }
                }
            }
            .buttonStyle(NavigationRow(selected: false))
            .accessibilityAddTraits(selected ? .isSelected : [])
            .accessibilityValue(expanded ? "Expanded" : "Collapsed")
            .help(path)
            .contextMenu {
                Button("New Chat", action: newChat).disabled(selected && model.selectedCheckout == nil)
                Button("Remove Project") { model.removeProject(path) }
            }
            // The plus button only shows on hover, which hides it from assistive technology.
            .accessibilityAction(named: "New Chat", newChat)

            Button(action: newChat) {
                Image(systemName: "plus").frame(width: 24, height: 24).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .foregroundStyle(.secondary)
            .disabled(selected && model.selectedCheckout == nil)
            .accessibilityLabel("New Chat in \(name)")
            .help("New Chat in \(name)")
            .opacity(hovered ? 1 : 0)
            .padding(.trailing, 4)
        }
        .onHover { inside in
            if inside { hoveredProject = path } else if hoveredProject == path { hoveredProject = nil }
        }
    }

    private func folderColor(_ path: String) -> Color {
        let colors: [Color] = [.blue, .orange, .green, .purple, .pink, .teal]
        return colors[(model.projects.firstIndex(of: path) ?? 0) % colors.count]
    }

    private var chats: some View {
        LazyVStack(alignment: .leading, spacing: 2) {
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
                    let showsAll = showsAllChats || threads.dropFirst(Self.shownChats).contains { $0.id == currentChat }
                    ForEach(showsAll ? threads : Array(threads.prefix(Self.shownChats))) { thread in
                        let selected = currentChat == thread.id
                        ThreadRow(model: model, thread: thread, selected: selected)
                            .id(thread.id)
                    }
                    if !showsAll, threads.count > Self.shownChats {
                        Button { showsAllChats = true } label: {
                            Text("Show \(threads.count - Self.shownChats) More").foregroundStyle(.secondary)
                        }
                        .buttonStyle(NavigationRow(selected: false))
                    }
                }
            }
        }
        .padding(.leading, 31)
        .overlay(alignment: .leading) {
            FolderBranch().stroke(Color.primary.opacity(0.14), style: .init(lineWidth: 2, lineCap: .round))
                .frame(width: 12)
                .padding(.leading, 17)
                .allowsHitTesting(false)
                .accessibilityHidden(true)
        }
    }

    private func note(_ text: String) -> some View {
        Text(text).font(.caption).foregroundStyle(.secondary).padding(8)
    }
}

/// The line that ties a folder to its chats, ending at the last one.
private struct FolderBranch: Shape {
    func path(in rect: CGRect) -> Path {
        var path = Path()
        let end = rect.maxY - 16, radius: CGFloat = 7
        path.move(to: CGPoint(x: rect.minX, y: rect.minY + 2))
        path.addLine(to: CGPoint(x: rect.minX, y: end - radius))
        path.addQuadCurve(to: CGPoint(x: rect.minX + radius, y: end), control: CGPoint(x: rect.minX, y: end))
        path.addLine(to: CGPoint(x: rect.maxX, y: end))
        return path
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
    var height: CGFloat = 32
    @Environment(\.colorSchemeContrast) private var contrast

    func makeBody(configuration: Configuration) -> some View {
        let fill = selected ? (contrast == .increased ? 0.22 : 0.1) : 0
        configuration.label
            .font(.system(size: 13, weight: .medium))
            .foregroundStyle(.primary)
            .padding(.horizontal, 9)
            .frame(maxWidth: .infinity, minHeight: height, alignment: .leading)
            .background(Color.primary.opacity(configuration.isPressed ? fill + 0.06 : fill),
                        in: .rect(cornerRadius: 8, style: .continuous))
            .contentShape(Rectangle())
    }
}
