import CallosumKit
import SwiftUI

private enum SidebarItem: Hashable {
    case project(String)
    case thread(workspace: String, id: String)
    case newChat

    init(_ thread: ProjectThread) {
        self = .thread(workspace: thread.workspace, id: thread.id)
    }
}

/// The selected project's chats sit under its folder, independent of which
/// checkout is currently in use. The sidebar List owns keyboard navigation.
struct SidebarView: View {
    let model: AppModel

    private var selectedItem: SidebarItem? {
        switch model.detail {
        case .conversation(let id):
            if let checkout = model.selectedCheckout {
                let workspace = checkout.url.resolvingSymlinksInPath().path
                let item = SidebarItem.thread(workspace: workspace, id: id)
                if model.projectThreads.value?.contains(where: { SidebarItem($0) == item }) == true {
                    return item
                }
            }
        case .newConversation: return .newChat
        default: break
        }
        return model.selectedProject.map(SidebarItem.project)
    }

    private var selection: Binding<SidebarItem?> {
        Binding { selectedItem } set: { item in
            guard let item, item != selectedItem else { return }
            switch item {
            case .project(let path):
                model.selectProject(path)
            case .thread:
                if let thread = model.projectThreads.value?.first(where: { SidebarItem($0) == item }) {
                    _ = model.openThread(thread)
                }
            case .newChat:
                model.newConversation()
            }
        }
    }

    var body: some View {
        List(selection: selection) {
            Section {
                ForEach(model.projects, id: \.self) { path in
                    Label {
                        Text((path as NSString).lastPathComponent)
                            .fontWeight(.medium)
                            .lineLimit(1)
                    } icon: {
                        Image(systemName: "folder.fill")
                            .foregroundStyle(.blue)
                    }
                    .padding(.vertical, 4)
                    .help(path)
                    .tag(SidebarItem.project(path))
                    .contextMenu {
                        Button("Remove Project") { model.removeProject(path) }
                    }
                    if path == model.selectedProject {
                        chats
                    }
                }
                if model.projects.isEmpty {
                    listNote("Add a project to get started.")
                }
            } header: {
                HStack {
                    Text("Projects")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.secondary)
                        .accessibilityAddTraits(.isHeader)
                    Spacer(minLength: 4)
                    Button { model.isAddingProject = true } label: {
                        Image(systemName: "plus")
                            .font(.caption.weight(.medium))
                            .foregroundStyle(.secondary)
                            .frame(width: 24, height: 24)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.borderless)
                    .accessibilityLabel("Add Project")
                    .help("Add Project (⌘O)")
                }
                .textCase(nil)
            }
        }
        .listStyle(.sidebar)
        .safeAreaInset(edge: .bottom, spacing: 0) {
            SettingsLink {
                Label("Settings", systemImage: "gearshape")
                    .foregroundStyle(.secondary)
            }
            .buttonStyle(.borderless)
            .help("Settings (⌘,)")
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 18)
            .padding(.vertical, 12)
        }
    }

    @ViewBuilder private var chats: some View {
        if model.selectedCheckout != nil {
            chatRow("New Chat", icon: "square.and.pencil")
                .help("New Chat (⌘N)")
                .tag(SidebarItem.newChat)
        }
        if model.callosum == nil {
            listNote("Chat history unavailable.")
                .help("Set the callosum command in Settings to see saved chats.")
        } else {
            switch model.projectThreads {
            case .idle: EmptyView()
            case .loading: listNote("Loading chats…")
            case .failed(let message):
                listNote("Couldn’t load chats.").help(message)
            case .loaded(let threads):
                ForEach(threads, id: \.id) { thread in
                    chatRow(thread.title, icon: "bubble.left")
                        .help(thread.title)
                        .tag(SidebarItem(thread))
                }
            }
        }
    }

    private func chatRow(_ title: String, icon: String) -> some View {
        Label {
            Text(title).lineLimit(1)
        } icon: {
            Image(systemName: icon)
                .imageScale(.small)
                .foregroundStyle(.secondary)
        }
        .padding(.leading, 17)
        .padding(.vertical, 3)
    }

    private func listNote(_ text: String) -> some View {
        Text(text)
            .font(.caption)
            .foregroundStyle(.secondary)
            .padding(.vertical, 4)
            .selectionDisabled()
    }
}
