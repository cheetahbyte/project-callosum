import CallosumKit
import SwiftUI

/// The selected checkout’s changes, activity and inbox beside the conversation.
/// Choosing a file or run opens it in place of the conversation; Back
/// returns to it.
struct InspectorView: View {
    @Bindable var model: AppModel

    var body: some View {
        if model.selectedCheckout != nil {
            VStack(spacing: 0) {
                Picker("Inspector Section", selection: $model.inspectorTab) {
                    ForEach(InspectorTab.allCases) { Text($0.title).tag($0) }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .controlSize(.small)
                .padding(.horizontal, 12)
                .padding(.vertical, 8)
                Divider()
                Group {
                    switch model.inspectorTab {
                    case .review: ReviewList(model: model)
                    case .activity: ActivityList(model: model)
                    case .inbox: InboxList(model: model)
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        } else {
            ContentUnavailableView("No Checkout Selected", systemImage: "arrow.triangle.branch",
                                   description: Text("Choose a checkout in the sidebar."))
        }
    }
}

/// Binds a list's selection to the detail column. Clearing the selection,
/// such as by clicking empty space, keeps what is open.
@MainActor
func detailSelection(_ model: AppModel) -> Binding<Detail?> {
    Binding { model.detail } set: { if let detail = $0 { model.selectDetail(detail) } }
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
                Button("Open Settings") { model.settingsPage = .general }
            }
        case .loaded(.failed(let error)):
            FailureView(title: "Review Failed", message: error.localizedDescription) { model.reloadReview() }
        case .loaded(.malformed(let message)):
            FailureView(title: "Unreadable Review Output", systemImage: "questionmark.folder",
                        message: "callosum-review printed something other than the expected JSON.\n\n\(message)") { model.reloadReview() }
        case .loaded(.ready(let snapshot)):
            VStack(spacing: 0) {
                HStack(spacing: 6) {
                    Label {
                        Text(snapshot.branch.isEmpty ? "Detached HEAD" : snapshot.branch)
                            .lineLimit(1)
                            .truncationMode(.middle)
                    } icon: {
                        Image(systemName: "arrow.triangle.branch").foregroundStyle(.secondary)
                    }
                    Text(shortHash(snapshot.head))
                        .monospaced()
                        .foregroundStyle(.secondary)
                        .accessibilityLabel("Commit \(snapshot.head)")
                    Spacer(minLength: 0)
                    Text("^[\(snapshot.files.count) file](inflect: true)")
                        .foregroundStyle(.secondary)
                        .monospacedDigit()
                        .fixedSize()
                }
                .font(.callout)
                .padding(.horizontal, 12)
                .padding(.vertical, 6)
                .accessibilityElement(children: .combine)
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
                                Spacer(minLength: 0)
                                if file.truncated {
                                    Image(systemName: "scissors")
                                        .foregroundStyle(.secondary)
                                        .help("Diff truncated")
                                        .accessibilityLabel("Diff truncated")
                                }
                                Text(file.status)
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                    .fixedSize()
                            }
                            .accessibilityElement(children: .combine)
                            .tag(Detail.file(file.path))
                        }
                    }
                    .listStyle(.plain)
                    .accessibilityLabel("Changed Files")
                }
            }
        }
    }
}
