import SwiftUI

private enum Filter: String, CaseIterable {
    case all, waiting, working, failed, done

    func shows(_ chat: Chat) -> Bool { self == .all || chat.state.rawValue == rawValue }
}

struct HomeView: View {
    @Bindable var model: Model
    @State private var query = ""
    @State private var filter = Filter.all
    @State private var showsHost = false
    @Namespace private var zoom

    var body: some View {
        NavigationStack(path: $model.path) {
            List {
                if !model.state.problem.isEmpty { problem.listRowSeparator(.hidden) }
                if query.isEmpty && filter == .all {
                    assistants.listRowSeparator(.hidden).listRowInsets(EdgeInsets())
                } else {
                    section("Assistants", shown.filter(\.project.isEmpty))
                }
                ForEach(projects, id: \.self) { project in
                    section(project, shown.filter { $0.project == project })
                }
                if model.state.outdated {
                    Text("Update Callosum on your computer to see project chats and answer questions here.")
                        .font(.footnote).foregroundStyle(.secondary).listRowSeparator(.hidden)
                }
            }
            .listStyle(.plain)
            .listSectionSpacing(.compact)
            .scrollEdgeEffectStyle(.soft, for: .all)
            .refreshable {
                act("refresh")
                try? await Task.sleep(for: .seconds(1))
            }
            .overlay { if shown.isEmpty { empty } }
            .safeAreaBar(edge: .top) { tabs }
            .navigationTitle("Chats")
            .toolbarTitleDisplayMode(.inlineLarge)
            .searchable(text: $query, prompt: "Search chats")
            .toolbar {
                DefaultToolbarItem(kind: .search, placement: .bottomBar)
                ToolbarItem(placement: .topBarTrailing) {
                    Button("Connection", systemImage: "desktopcomputer") { showsHost = true }
                }
            }
            .sheet(isPresented: $showsHost) { HostView(model: model) }
            .navigationDestination(for: String.self) { id in
                ChatView(model: model, id: id).navigationTransition(.zoom(sourceID: id, in: zoom))
            }
        }
        .tint(.primary)
    }

    private var shown: [Chat] {
        model.state.chats.filter { chat in
            filter.shows(chat) && (query.isEmpty || "\(chat.title) \(chat.preview) \(chat.project)".localizedCaseInsensitiveContains(query))
        }
    }

    private var projects: [String] {
        shown.reduce(into: []) { if !$1.project.isEmpty && !$0.contains($1.project) { $0.append($1.project) } }
    }

    @ViewBuilder private var empty: some View {
        if model.state.phase == .connecting {
            ProgressView("Connecting to \(model.state.host)")
        } else if !query.isEmpty {
            ContentUnavailableView.search(text: query)
        } else if filter != .all {
            ContentUnavailableView("No \(filter.rawValue) chats", systemImage: "bubble")
        } else if model.state.phase == .ready {
            ContentUnavailableView("No assistants yet", systemImage: "bubble", description: Text("Create one in Callosum on your computer."))
        }
    }

    private var problem: some View {
        Label(model.state.problem, systemImage: "wifi.exclamationmark")
            .font(.subheadline).padding(14).frame(maxWidth: .infinity, alignment: .leading)
            .background(Color.reply, in: .rect(cornerRadius: 16))
    }

    private var tabs: some View {
        ScrollView(.horizontal) {
            HStack(spacing: 6) {
                ForEach(Filter.allCases, id: \.self) { tab in
                    let count = model.state.chats.count { tab.shows($0) }
                    let selected = tab == filter
                    Button { withAnimation(.snappy) { filter = tab } } label: {
                        HStack(spacing: 5) {
                            Text(tab.rawValue.capitalized)
                            if tab != .all && tab != .done && count > 0 {
                                Text(count, format: .number).monospacedDigit().opacity(0.6).contentTransition(.numericText())
                            }
                        }
                        .font(.subheadline.weight(.medium))
                        .foregroundStyle(selected ? Color(uiColor: .systemBackground) : .primary)
                        .padding(.horizontal, 10.5).frame(minHeight: 34)
                        .background(selected ? Color.primary : Color(uiColor: .secondarySystemFill), in: .capsule)
                        .frame(minHeight: 44).contentShape(.rect)
                    }
                    .buttonStyle(PressStyle()).accessibilityAddTraits(selected ? .isSelected : [])
                }
            }.padding(.horizontal, 16)
        }
        .scrollIndicators(.hidden)
        .sensoryFeedback(.selection, trigger: filter)
    }

    private var assistants: some View {
        ScrollView(.horizontal) {
            HStack(alignment: .bottom, spacing: 4) {
                ForEach(model.state.chats.filter(\.project.isEmpty)) { chat in
                    Button { model.path.append(chat.id) } label: { pinned(chat) }
                        .buttonStyle(PressStyle())
                        .containerRelativeFrame(.horizontal, count: 3, spacing: 4)
                        .matchedTransitionSource(id: chat.id, in: zoom)
                }
            }.scrollTargetLayout()
        }
        .scrollIndicators(.hidden).scrollTargetBehavior(.viewAligned).scrollClipDisabled()
        .contentMargins(.horizontal, 12)
        .padding(.top, 14).padding(.bottom, 16)
    }

    private func pinned(_ chat: Chat) -> some View {
        VStack(spacing: 2) {
            if chat.state == .waiting {
                Text(chat.preview)
                    .font(.footnote.weight(.medium)).foregroundStyle(model.ink(chat.assistant)).lineLimit(2).multilineTextAlignment(.leading)
                    .padding(.horizontal, 12).padding(.vertical, 8)
                    .background(model.tint(chat.assistant), in: .rect(cornerRadius: 17))
                    .transition(.scale(0.9, anchor: .bottom).combined(with: .opacity))
            }
            Mascot(look: model.state.looks[chat.assistant], state: chat.state, size: 104)
            Text(chat.title).font(.headline).lineLimit(1)
            Text(status(chat)).font(.footnote).foregroundStyle(.secondary).lineLimit(1).minimumScaleFactor(0.8)
        }
        .frame(maxWidth: .infinity).contentShape(.rect)
        .accessibilityElement(children: .combine)
    }

    private func status(_ chat: Chat) -> String {
        switch chat.state {
        case .waiting: "Needs an answer"
        case .working: "Working"
        case .failed: "Failed"
        default: chat.updated.shortLabel.isEmpty ? "Say hello" : chat.updated.shortLabel
        }
    }

    @ViewBuilder private func section(_ title: String, _ chats: [Chat]) -> some View {
        if !chats.isEmpty {
            Section {
                ForEach(chats) { chat in
                    row(chat).listRowSeparator(chat.id == chats.last?.id ? .hidden : .visible, edges: .bottom)
                }.listRowSeparator(.hidden, edges: .top)
            } header: {
                Text(title).font(.subheadline.weight(.semibold)).foregroundStyle(Color(uiColor: .secondaryLabel)).textCase(nil)
            }
        }
    }

    private func row(_ chat: Chat) -> some View {
        Button { model.path.append(chat.id) } label: {
            HStack(spacing: 12) {
                if chat.assistant.isEmpty {
                    Image(systemName: "bubble").font(.title2).foregroundStyle(.secondary).frame(width: 44, height: 44)
                } else {
                    Mascot(look: model.state.looks[chat.assistant], state: chat.state, animated: chat.state == .working, size: 44)
                }
                VStack(alignment: .leading, spacing: 2) {
                    HStack(alignment: .firstTextBaseline) {
                        Text(chat.title).font(.body.weight(.semibold)).lineLimit(1)
                        Spacer(minLength: 8)
                        Text(chat.updated.shortLabel).font(.subheadline).foregroundStyle(.secondary)
                    }
                    detail(chat)
                }
            }.contentShape(.rect)
        }
        .matchedTransitionSource(id: chat.id, in: zoom)
        .alignmentGuide(.listRowSeparatorLeading) { _ in 56 }
    }

    @ViewBuilder private func detail(_ chat: Chat) -> some View {
        HStack(spacing: 6) {
            switch chat.state {
            case .working:
                ProgressView().controlSize(.mini)
                Text("Working")
            case .waiting:
                Image(systemName: "questionmark.circle.fill").foregroundStyle(model.tint(chat.assistant)).accessibilityLabel("Waiting")
                Text(chat.preview).foregroundStyle(.primary)
            case .failed:
                Image(systemName: "exclamationmark.circle.fill").foregroundStyle(.red)
                Text("Failed")
            default:
                Text(chat.preview.isEmpty ? "Done" : chat.preview)
            }
        }.font(.subheadline).foregroundStyle(.secondary).lineLimit(1)
    }
}

private struct HostView: View {
    let model: Model
    @Environment(\.dismiss) private var dismiss
    @State private var removing = false

    var body: some View {
        NavigationStack {
            List {
                Section {
                    LabeledContent("Address", value: model.state.host)
                    LabeledContent("Status", value: status)
                } footer: {
                    Text("Chats and work stay on that computer. This phone only shows them.")
                }
                Button("Remove this computer", role: .destructive) { removing = true }
                    .confirmationDialog("Remove this computer?", isPresented: $removing, titleVisibility: .visible) {
                        Button("Remove", role: .destructive) {
                            dismiss()
                            act("unpair")
                        }
                    } message: { Text("You need a new invitation to connect again. Nothing on the computer is deleted.") }
            }
            .navigationTitle("Connection").toolbarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Close", systemImage: "xmark") { dismiss() } } }
        }
        .presentationDetents([.medium])
    }

    private var status: String {
        switch model.state.phase {
        case .ready: "Connected"
        case .offline: "Can’t be reached"
        case .refused: "Access removed"
        default: "Connecting"
        }
    }
}
