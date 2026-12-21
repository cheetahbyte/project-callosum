import CallosumKit
import SwiftUI

/// Projects own chats. A thread carries its checkout; Git never needs its own row.
struct SidebarView: View {
    let model: AppModel
    @AppStorage("sidebarProjectsExpanded") private var projectsExpanded = true
    @State private var folderCollapsed = false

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
                    LazyVStack(alignment: .leading, spacing: 3) {
                        sidebarAssistants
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
            Button { model.settingsPage = .general } label: {
                Label("Settings", systemImage: "gearshape")
            }
            .buttonStyle(NavigationRow(selected: model.showingSettings))
            .accessibilityAddTraits(model.showingSettings ? .isSelected : [])
            .help("Settings (⌘,)")
            .padding(10)
        }
        .task(id: model.projects) {
            model.prefetchProjects()
        }
        .task(id: model.projectThreads.value?.map(\.id)) {
            model.prefetchTurns()
        }
    }

    @ViewBuilder private var sidebarAssistants: some View {
        HStack {
            Text("Assistants").accessibilityAddTraits(.isHeader)
            Spacer()
            Button { model.reloadAssistantChats() } label: {
                Image(systemName: "arrow.clockwise")
                    .frame(width: 24, height: 24)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(model.callosum == nil)
            .accessibilityLabel("Refresh Assistants")
            .help("Refresh Assistants")
        }
        .font(.subheadline.weight(.semibold))
        .foregroundStyle(.secondary)
        .padding(.horizontal, 9)
        .frame(minHeight: 30)
        .padding(.top, 10)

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
                    let selected = !model.showingSettings && model.standaloneChat?.assistant.id == assistant.id
                    Button { model.openStandaloneChat(assistant.id) } label: {
                        HStack(spacing: 9) {
                            AssistantAvatarView(avatar: assistant.avatar)
                                .frame(width: 18, height: 18)
                            Text(assistant.name).lineLimit(1).truncationMode(.tail)
                        }
                    }
                    .buttonStyle(NavigationRow(selected: selected))
                    .accessibilityAddTraits(selected ? .isSelected : [])
                    .help("Chat with \(assistant.name)")
                }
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
            ChatLabel(title: thread.title, icon: selected ? "bubble.left.fill" : "bubble.left", selected: selected)
        }
        .buttonStyle(NavigationRow(selected: selected))
        .accessibilityAddTraits(selected ? .isSelected : [])
        .help(thread.title)
    }
}

private struct ChatLabel: View {
    let title: String
    let icon: String
    let selected: Bool

    var body: some View {
        HStack(spacing: 9) {
            Image(systemName: icon)
                .foregroundStyle(selected ? Color.accentColor : Color.secondary)
                .frame(width: 16)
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
