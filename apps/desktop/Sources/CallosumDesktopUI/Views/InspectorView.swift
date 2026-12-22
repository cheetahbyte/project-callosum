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
                .padding(.horizontal, 12)
                .padding(.vertical, 8)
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
            if snapshot.files.isEmpty {
                ContentUnavailableView("No Changes", systemImage: "checkmark.circle",
                                       description: Text("The checkout has no changes to review."))
            } else {
                List(selection: detailSelection(model)) {
                    Section {
                        ForEach(snapshot.files) { file in
                            ReviewFileRow(file: file).tag(Detail.file(file.path))
                        }
                    } header: {
                        HStack(spacing: 6) {
                            Text("^[\(snapshot.files.count) Changed File](inflect: true)").monospacedDigit()
                            Spacer(minLength: 0)
                            Text(shortHash(snapshot.head))
                                .monospaced()
                                .fontWeight(.regular)
                                .accessibilityLabel("Commit \(snapshot.head)")
                        }
                        .accessibilityElement(children: .combine)
                        .help("\(snapshot.branch.isEmpty ? "Detached HEAD" : snapshot.branch) · \(snapshot.root)")
                    }
                }
                .listStyle(.sidebar)
                .accessibilityLabel("Changed Files")
            }
        }
    }
}

private struct ReviewFileRow: View {
    let file: ReviewFile

    var body: some View {
        let name = (file.path as NSString).lastPathComponent
        let folder = (file.path as NSString).deletingLastPathComponent
        let status = ReviewStatus(porcelain: file.status)
        HStack(spacing: 8) {
            VStack(alignment: .leading, spacing: 1) {
                Text(name).lineLimit(1).truncationMode(.middle)
                if !folder.isEmpty {
                    Text(folder)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .truncationMode(.head)
                }
            }
            Spacer(minLength: 0)
            if file.truncated {
                Image(systemName: "scissors")
                    .foregroundStyle(.secondary)
                    .help("Diff truncated")
                    .accessibilityLabel("Diff truncated")
            }
            Text(status.letter)
                .font(.callout.weight(.medium).monospaced())
                .foregroundStyle(status.tint)
                .help(status.title)
                .accessibilityLabel(status.title)
        }
        .padding(.vertical, 2)
        .help(file.path)
        .accessibilityElement(children: .combine)
    }
}

/// Git's two-column status code, as one letter and a name.
struct ReviewStatus: Equatable {
    let letter: String
    let title: String

    init(porcelain code: String) {
        // A conflict is any code with U, or both sides added or deleted.
        if code.contains("U") || code == "AA" || code == "DD" {
            (letter, title) = ("!", "Conflicted")
            return
        }
        // The index column says how the file differs from HEAD; the other only applies without it,
        // except that a file deleted from the worktree is gone either way.
        switch code.hasSuffix("D") ? "D" : code.first(where: { $0 != "." && $0 != " " }) {
        case "M": (letter, title) = ("M", "Modified")
        case "A": (letter, title) = ("A", "Added")
        case "D": (letter, title) = ("D", "Deleted")
        case "R": (letter, title) = ("R", "Renamed")
        case "C": (letter, title) = ("C", "Copied")
        case "T": (letter, title) = ("T", "Type Changed")
        case "?": (letter, title) = ("U", "Untracked")
        default: (letter, title) = (code, code)
        }
    }

    var tint: Color {
        switch letter {
        case "A", "U": Color(nsColor: .systemGreen)
        case "D", "!": Color(nsColor: .systemRed)
        case "M", "T": Color(nsColor: .systemOrange)
        case "R", "C": Color(nsColor: .systemBlue)
        default: .secondary
        }
    }
}
