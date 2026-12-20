import CallosumKit
import SwiftUI

struct ContentColumn: View {
    @Bindable var model: AppModel

    var body: some View {
        if let checkout = model.selectedCheckout {
            VStack(spacing: 0) {
                Picker("Show", selection: $model.tab) {
                    ForEach(ContentTab.allCases) { Text($0.title).tag($0) }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .padding(10)
                Divider()
                Group {
                    switch model.tab {
                    case .conversations: ConversationsList(model: model)
                    case .activity: ActivityList(model: model)
                    case .review: ReviewList(model: model)
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
            .navigationTitle(checkout.branch ?? checkout.name)
            .navigationSubtitle(checkout.path)
        } else {
            ContentUnavailableView("No Checkout Selected", systemImage: "arrow.triangle.branch",
                                   description: Text("Choose a checkout in the sidebar."))
        }
    }
}

/// Binds a list's selection to the detail column.
@MainActor
private func detailSelection(_ model: AppModel) -> Binding<Detail?> {
    Binding { model.detail } set: { model.selectDetail($0) }
}

private struct ConversationsList: View {
    let model: AppModel

    var body: some View {
        if model.callosum == nil {
            CallosumMissingView()
        } else {
            switch model.conversations {
            case .idle, .loading:
                LoadingView(title: "Loading conversations\u{2026}")
            case .failed(let message):
                FailureView(title: "Could Not List Conversations", message: message) { model.reloadConversations() }
            case .loaded(let list) where list.isEmpty:
                ContentUnavailableView {
                    Label("No Saved Conversations", systemImage: "bubble.left.and.bubble.right")
                } description: {
                    Text("Conversations started in this checkout appear here.")
                } actions: {
                    Button("New Conversation") { model.newConversation() }
                }
            case .loaded(let list):
                List(selection: detailSelection(model)) {
                    Button { model.newConversation() } label: {
                        Label("New Conversation", systemImage: "square.and.pencil")
                    }
                    .buttonStyle(.borderless)
                    ForEach(list) { conversation in
                        VStack(alignment: .leading, spacing: 2) {
                            Text(conversation.id)
                                .font(.body.monospaced())
                                .lineLimit(1)
                                .truncationMode(.middle)
                            HStack {
                                Text(conversation.state)
                                Spacer()
                                Text(conversation.updated, format: .relative(presentation: .named))
                                    .monospacedDigit()
                                    .help(conversation.updated.formatted(date: .abbreviated, time: .standard))
                            }
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        }
                        .padding(.vertical, 2)
                        .tag(Detail.conversation(conversation.id))
                    }
                }
            }
        }
    }
}

private struct ActivityList: View {
    let model: AppModel
    @State private var entry = ""

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 6) {
                TextField("Run ID", text: $entry)
                    .textFieldStyle(.roundedBorder)
                    .font(.body.monospaced())
                    .onSubmit(open)
                Button("Open", action: open)
                    .disabled(entry.trimmingCharacters(in: .whitespaces).isEmpty)
            }
            .padding(10)
            Divider()
            if model.activity.isEmpty {
                ContentUnavailableView("No Known Runs", systemImage: "clock.arrow.circlepath",
                                       description: Text("Runs appear here after a follow-up you send, when you open a run from a conversation or file, or when you enter a run ID."))
            } else {
                List(selection: detailSelection(model)) {
                    ForEach(model.activity, id: \.self) { id in
                        Text(id)
                            .font(.body.monospaced())
                            .lineLimit(1)
                            .truncationMode(.middle)
                            .tag(Detail.run(id))
                    }
                }
            }
        }
    }

    private func open() {
        let id = entry.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !id.isEmpty else { return }
        model.openRun(id)
        entry = ""
    }
}

private struct ReviewList: View {
    let model: AppModel

    var body: some View {
        switch model.review {
        case .idle, .loading:
            LoadingView(title: "Loading changes\u{2026}")
        case .failed(let message):
            FailureView(title: "Review Failed", message: message) { model.reloadReview() }
        case .loaded(.missing(let path)):
            ContentUnavailableView {
                Label("Review Unavailable", systemImage: "doc.text.magnifyingglass")
            } description: {
                if let path {
                    Text("callosum-review at \(path) could not be started. Check the path in Settings or CALLOSUM_REVIEW_BIN.")
                } else {
                    Text("callosum-review was not found. Set its path in Settings, set CALLOSUM_REVIEW_BIN, or place it next to callosum. Conversations and activity still work.")
                }
            } actions: {
                SettingsLink { Text("Open Settings\u{2026}") }
            }
        case .loaded(.failed(let error)):
            FailureView(title: "Review Failed", message: error.localizedDescription) { model.reloadReview() }
        case .loaded(.malformed(let message)):
            FailureView(title: "Unreadable Review Output", systemImage: "questionmark.folder",
                        message: "callosum-review printed something other than the expected JSON.\n\n\(message)") { model.reloadReview() }
        case .loaded(.ready(let snapshot)):
            VStack(spacing: 0) {
                HStack(spacing: 6) {
                    Image(systemName: "arrow.triangle.branch").foregroundStyle(.secondary)
                    Text(snapshot.branch.isEmpty ? "detached" : snapshot.branch).lineLimit(1)
                    Text(shortHash(snapshot.head)).monospaced().foregroundStyle(.secondary)
                    Spacer()
                    Text("^[\(snapshot.files.count) file](inflect: true)").foregroundStyle(.secondary).monospacedDigit()
                }
                .font(.callout)
                .padding(.horizontal, 12)
                .padding(.vertical, 6)
                .help(snapshot.root)
                Divider()
                if snapshot.files.isEmpty {
                    ContentUnavailableView("No Changes", systemImage: "checkmark.circle",
                                           description: Text("The checkout has no changes to review."))
                } else {
                    List(selection: detailSelection(model)) {
                        ForEach(snapshot.files) { file in
                            HStack(spacing: 8) {
                                Text(file.path)
                                    .lineLimit(1)
                                    .truncationMode(.head)
                                    .help(file.path)
                                Spacer()
                                if file.truncated { Image(systemName: "scissors").foregroundStyle(.secondary).help("Diff truncated").accessibilityLabel("Diff truncated") }
                                Badge(text: file.status)
                            }
                            .tag(Detail.file(file.path))
                        }
                    }
                }
            }
        }
    }
}
