import SwiftUI

enum Filter: String, CaseIterable {
    case all, waiting, working, failed, done

    func shows(_ chat: Chat) -> Bool { self == .all || chat.state.rawValue == rawValue }
}

struct HomeView: View {
    @State var store: Store
    @State private var query = ""
    @State private var filter = Filter(rawValue: UserDefaults.standard.string(forKey: "filter") ?? "") ?? .all
    @State private var composing = false
    @Namespace private var zoom

    var body: some View {
        NavigationStack(path: $store.path) {
            List {
                if query.isEmpty && filter == .all {
                    assistants.listRowSeparator(.hidden).listRowInsets(EdgeInsets())
                } else {
                    section("Assistants", shown.filter { $0.project.isEmpty })
                }
                ForEach(store.projects, id: \.self) { project in
                    section(project, shown.filter { $0.project == project })
                }
            }
            .listStyle(.plain)
            .listSectionSpacing(.compact)
            .scrollEdgeEffectStyle(.soft, for: .all)
            .overlay {
                if shown.isEmpty {
                    if query.isEmpty {
                        ContentUnavailableView("No \(filter.rawValue) chats", systemImage: "bubble")
                    } else {
                        ContentUnavailableView.search(text: query)
                    }
                }
            }
            .safeAreaBar(edge: .top) { tabs }
            .navigationTitle("Chats")
            .toolbarTitleDisplayMode(.inlineLarge)
            .searchable(text: $query, prompt: "Search chats")
            .toolbar {
                DefaultToolbarItem(kind: .search, placement: .bottomBar)
                ToolbarSpacer(.fixed, placement: .bottomBar)
                ToolbarItem(placement: .bottomBar) {
                    Button("New chat", systemImage: "square.and.pencil") { composing = true }
                }
            }
            .sheet(isPresented: $composing) { NewChatView(store: store) }
            .navigationDestination(for: String.self) { id in
                ChatView(store: store, id: id).navigationTransition(.zoom(sourceID: id, in: zoom))
            }
        }
        .tint(.primary)
    }

    private var shown: [Chat] {
        store.chats.filter { chat in
            filter.shows(chat) && (query.isEmpty || "\(chat.title) \(chat.preview) \(chat.project)".localizedCaseInsensitiveContains(query))
        }
    }

    private var tabs: some View {
        ScrollView(.horizontal) {
            HStack(spacing: 6) {
                ForEach(Filter.allCases, id: \.self) { tab in
                    let count = store.chats.count { tab.shows($0) }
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
                        .padding(.horizontal, 10.5).frame(height: 34)
                        .background(selected ? Color.primary : Color(uiColor: .secondarySystemFill), in: .capsule)
                        .frame(height: 44).contentShape(.rect)
                    }
                    .buttonStyle(PressStyle()).accessibilityAddTraits(selected ? .isSelected : [])
                }
            }.padding(.horizontal, 16)
        }
        .scrollIndicators(.hidden)
        .sensoryFeedback(.selection, trigger: filter)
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

    private var assistants: some View {
        HStack(alignment: .bottom, spacing: 4) {
            ForEach(store.chats.filter { $0.project.isEmpty }) { chat in
                Button { store.path.append(chat.id) } label: { pinned(chat) }
                    .buttonStyle(PressStyle())
                    .matchedTransitionSource(id: chat.id, in: zoom)
            }
        }
        .padding(.horizontal, 12).padding(.top, 14).padding(.bottom, 16)
    }

    private func pinned(_ chat: Chat) -> some View {
        VStack(spacing: 2) {
            if chat.state == .waiting {
                Text(chat.preview)
                    .font(.footnote.weight(.medium)).foregroundStyle(.white)
                    .multilineTextAlignment(.leading).lineLimit(2).fixedSize(horizontal: false, vertical: true)
                    .padding(.horizontal, 12).padding(.vertical, 8)
                    .background(store.tint(of: chat), in: .rect(cornerRadius: 17))
                    .transition(.scale(0.9, anchor: .bottom).combined(with: .opacity))
            }
            Mascot(assistant: chat.assistant, state: chat.state).frame(width: 104, height: 104)
            Text(chat.title).font(.headline)
            Text(chat.status).font(.footnote).foregroundStyle(.secondary).lineLimit(1).minimumScaleFactor(0.8)
        }
        .frame(maxWidth: .infinity)
        .contentShape(.rect)
        .accessibilityElement(children: .combine)
    }

    private func row(_ chat: Chat) -> some View {
        Button { store.path.append(chat.id) } label: {
            HStack(spacing: 12) {
                Group {
                    if chat.assistant.isEmpty {
                        Image(systemName: "bubble").font(.title2).foregroundStyle(.secondary)
                    } else {
                        Mascot(assistant: chat.assistant, state: chat.state, animated: chat.state == .working)
                    }
                }.frame(width: 44, height: 44)
                VStack(alignment: .leading, spacing: 2) {
                    HStack(alignment: .firstTextBaseline) {
                        Text(chat.title).font(.body.weight(.semibold)).lineLimit(1)
                        Spacer(minLength: 8)
                        Text(chat.status).font(.subheadline).foregroundStyle(.secondary)
                    }
                    HStack(spacing: 6) {
                        switch chat.state {
                        case .working: ProgressView().controlSize(.mini)
                        case .waiting: Image(systemName: "questionmark.circle.fill").foregroundStyle(store.tint(of: chat)).accessibilityLabel("Waiting")
                        case .failed: Image(systemName: "exclamationmark.circle.fill").foregroundStyle(.red).accessibilityLabel("Failed")
                        default: EmptyView()
                        }
                        Text(chat.preview.isEmpty ? "Running commands" : chat.preview).foregroundStyle(chat.state == .waiting ? .primary : .secondary).lineLimit(1)
                    }.font(.subheadline)
                }
            }
            .contentShape(.rect)
        }
        .matchedTransitionSource(id: chat.id, in: zoom)
        .alignmentGuide(.listRowSeparatorLeading) { _ in 56 }
    }
}

struct PressStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.scaleEffect(configuration.isPressed ? 0.96 : 1).animation(.snappy(duration: 0.2), value: configuration.isPressed)
    }
}

private struct NewChatView: View {
    let store: Store
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            List {
                Section {
                    HStack(spacing: 4) {
                        ForEach(store.assistants) { assistant in
                            Button { open { store.path = [assistant.id] } } label: {
                                VStack(spacing: 2) {
                                    Mascot(assistant: assistant.id).frame(width: 72, height: 72)
                                    Text(assistant.name).font(.subheadline.weight(.medium))
                                }.frame(maxWidth: .infinity).contentShape(.rect)
                            }.buttonStyle(PressStyle())
                        }
                    }
                }.listRowBackground(Color.clear).listRowInsets(EdgeInsets())
                Section("In a project") {
                    ForEach(store.projects, id: \.self) { project in
                        Button { open { store.newChat(in: project) } } label: {
                            Label(project, systemImage: "folder").frame(maxWidth: .infinity, alignment: .leading).contentShape(.rect)
                        }
                    }
                }
            }
            .navigationTitle("New chat").toolbarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Close", systemImage: "xmark") { dismiss() } } }
        }
        .tint(.primary)
        .presentationDetents([.medium])
    }

    private func open(_ chat: () -> Void) {
        dismiss()
        chat()
    }
}
