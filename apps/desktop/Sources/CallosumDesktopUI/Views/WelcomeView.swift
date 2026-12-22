import CallosumKit
import SwiftUI

/// What the window opens to: talk to an assistant, or pick up recent work.
struct WelcomeView: View {
    let model: AppModel

    var body: some View {
        ScrollView {
            VStack(spacing: 28) {
                if model.callosum == nil {
                    CallosumMissingView(model: model)
                } else {
                    greeting
                    recents
                }
                projectActions
            }
            .frame(maxWidth: 460)
            .padding(24)
            .frame(maxWidth: .infinity)
        }
        .defaultScrollAnchor(.center)
        .scrollBounceBehavior(.basedOnSize)
    }

    private var assistants: [Assistant] { model.assistants.assistants.value ?? [] }

    @ViewBuilder private var greeting: some View {
        VStack(spacing: 16) {
            if assistants.count == 1, let assistant = assistants.first {
                AssistantAvatarView(avatar: assistant.avatar).frame(width: 88, height: 88)
            }
            Text(Self.greeting(at: .now))
                .font(.largeTitle.weight(.semibold))
                .accessibilityAddTraits(.isHeader)
            if assistants.count == 1, let assistant = assistants.first {
                Button("Chat with \(assistant.name)") { model.openStandaloneChat(assistant.id) }
                    .buttonStyle(.glassProminent)
                    .controlSize(.large)
                    .keyboardShortcut(.defaultAction)
            } else if !assistants.isEmpty {
                HStack(alignment: .top, spacing: 20) {
                    // The sidebar lists every assistant.
                    ForEach(assistants.prefix(4)) { assistant in
                        Button { model.openStandaloneChat(assistant.id) } label: {
                            VStack(spacing: 8) {
                                AssistantAvatarView(avatar: assistant.avatar).frame(width: 64, height: 64)
                                Text(assistant.name).lineLimit(1).truncationMode(.tail)
                            }
                            .frame(width: 88)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("Chat with \(assistant.name)")
                        .help("Chat with \(assistant.name)")
                    }
                }
            } else if case .loaded = model.assistants.assistants {
                Button("Create an Assistant…") { model.showAssistants() }
                    .controlSize(.large)
            }
        }
    }

    @ViewBuilder private var recents: some View {
        let recents = model.recentThreads(limit: 5)
        if !recents.isEmpty {
            VStack(alignment: .leading, spacing: 2) {
                Text("Continue")
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(.secondary)
                    .accessibilityAddTraits(.isHeader)
                    .padding(.horizontal, 9)
                    .padding(.bottom, 4)
                ForEach(recents) { recent in
                    Button { model.openRecentThread(recent) } label: {
                        HStack(spacing: 9) {
                            Image(systemName: "bubble.left")
                                .foregroundStyle(.secondary)
                                .frame(width: 18)
                                .accessibilityHidden(true)
                            VStack(alignment: .leading, spacing: 1) {
                                Text(recent.thread.title).lineLimit(1).truncationMode(.tail)
                                if model.projects.count > 1 {
                                    Text((recent.project as NSString).lastPathComponent)
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                        .lineLimit(1)
                                }
                            }
                            Spacer(minLength: 12)
                            Text(recent.thread.updated, format: .relative(presentation: .named))
                                .font(.callout)
                                .foregroundStyle(.secondary)
                                .fixedSize()
                        }
                        .padding(.vertical, 4)
                    }
                    .buttonStyle(NavigationRow(selected: false))
                    .help(recent.thread.title)
                }
            }
        }
    }

    private var projectActions: some View {
        HStack(spacing: 10) {
            if model.projects.count == 1, let path = model.projects.first {
                Button("New Conversation", systemImage: "square.and.pencil") { model.selectProject(path) }
                    .help("New conversation in \((path as NSString).lastPathComponent)")
            } else if !model.projects.isEmpty {
                Menu("New Conversation", systemImage: "square.and.pencil") {
                    ForEach(model.projects, id: \.self) { path in
                        Button((path as NSString).lastPathComponent) { model.selectProject(path) }.help(path)
                    }
                }
                .fixedSize()
            }
            Button("Add Project…", systemImage: "folder.badge.plus") { model.isAddingProject = true }
        }
        .buttonStyle(.bordered)
    }

    static func greeting(at date: Date, calendar: Calendar = .current) -> String {
        switch calendar.component(.hour, from: date) {
        case 5..<12: "Good morning"
        case 12..<18: "Good afternoon"
        default: "Good evening"
        }
    }
}
