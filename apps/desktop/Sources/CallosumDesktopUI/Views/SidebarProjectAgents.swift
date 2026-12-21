import CallosumKit
import SwiftUI

struct SidebarProjectAgents: View {
    let isActive: Bool
    let chats: ProjectAgentChatsModel
    let onOpen: () -> Void
    let reload: () -> Void

    var body: some View {
        HStack {
            Text("Project Agents").accessibilityAddTraits(.isHeader)
            Spacer()
            Button(action: reload) {
                Image(systemName: "arrow.clockwise")
                    .frame(width: 24, height: 24)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Refresh Project Agents")
            .help("Refresh Project Agents")
        }
        .font(.subheadline.weight(.semibold))
        .foregroundStyle(.secondary)
        .padding(.horizontal, 9)
        .frame(minHeight: 30)
        .padding(.top, 10)

        switch chats.entries {
        case .idle, .loading:
            note("Loading agents…")
        case .failed(let reason):
            note("Couldn’t load project agents.").help(reason)
        case .loaded(let entries) where entries.isEmpty:
            note("No project agents yet. Configure an assistant to get started.")
        case .loaded(let entries):
            ForEach(entries) { entry in
                let selected = isActive && chats.selected?.entry.id == entry.id
                Button { onOpen(); chats.open(entry) } label: {
                    HStack(spacing: 9) {
                        Image(systemName: selected ? "person.crop.circle.fill" : "person.crop.circle")
                            .foregroundStyle(selected ? Color.accentColor : Color.secondary)
                            .frame(width: 18)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(entry.name).font(.body)
                            Text(entry.projectName).font(.caption).foregroundStyle(.secondary)
                        }
                        .lineLimit(1)
                    }
                }
                .accessibilityLabel("\(entry.name), \(entry.projectName)")
                .buttonStyle(NavigationRow(selected: selected))
                .accessibilityAddTraits(selected ? .isSelected : [])
                .help("Chat with \(entry.name) · \(entry.projectName)")
            }
        }
    }

    private func note(_ text: String) -> some View {
        Text(text).font(.caption).foregroundStyle(.secondary).padding(.horizontal, 9).padding(.vertical, 4)
    }
}
