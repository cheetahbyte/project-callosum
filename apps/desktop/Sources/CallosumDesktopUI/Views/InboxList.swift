import CallosumKit
import SwiftUI

/// Historical assistant results alongside, not in place of, the conversation.
struct InboxList: View {
    let model: AppModel

    var body: some View {
        if model.callosum == nil {
            CallosumMissingView(model: model)
        } else {
            VStack(spacing: 0) {
                HStack {
                    Text("Latest Checks")
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(.secondary)
                        .accessibilityAddTraits(.isHeader)
                    Spacer()
                    if model.isOpeningInboxResult {
                        ProgressView().controlSize(.small).accessibilityLabel("Opening saved conversation")
                    }
                    Button { model.reloadInbox() } label: {
                        Label("Refresh Inbox", systemImage: "arrow.clockwise")
                    }
                    .labelStyle(.iconOnly)
                    .buttonStyle(.borderless)
                    .accessibilityLabel("Refresh Inbox")
                    .help("Refresh Inbox")
                    .disabled(model.inbox == .loading)
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 4)
                if let message = model.inboxResultError {
                    ScrollView {
                        Label(message, systemImage: "exclamationmark.triangle")
                            .font(.callout)
                            .textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(12)
                    }
                    .frame(maxHeight: 100)
                }
                results
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
    }

    @ViewBuilder private var results: some View {
        switch model.inbox {
        case .idle:
            ContentUnavailableView("Inbox Not Loaded", systemImage: "tray",
                                   description: Text("Refresh Inbox to load the latest checks."))
        case .loading:
            LoadingView(title: "Loading inbox…")
        case .failed(let message):
            FailureView(title: "Inbox Unavailable", message: message) { model.reloadInbox() }
        case .loaded(let items) where items.isEmpty:
            ContentUnavailableView("No Checks Yet", systemImage: "tray",
                                   description: Text("No responsibility has a recorded check in this checkout."))
        case .loaded(let items):
            List(items) { item in
                VStack(alignment: .leading, spacing: 6) {
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Text(item.assistantName)
                            .font(.headline)
                            .foregroundStyle(.primary)
                            .accessibilityAddTraits(.isHeader)
                        Spacer(minLength: 0)
                        Text(item.live ? "Running" : item.outcome.replacingOccurrences(of: "_", with: " ").capitalized)
                            .font(.caption)
                            .multilineTextAlignment(.trailing)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    Text("Responsibility: \(item.responsibilityID)")
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .help(item.responsibilityID)
                    Text(item.triggered.formatted(date: .abbreviated, time: .shortened))
                        .monospacedDigit()
                    if let reason = model.inboxResultUnavailable(item) {
                        Text(reason)
                    } else {
                        Button("Open Conversation") { model.openInboxResult(item) }
                            .buttonStyle(.bordered)
                            .controlSize(.small)
                            .accessibilityHint("Opens the saved conversation for \(item.assistantName)")
                            .disabled(model.isOpeningInboxResult)
                    }
                    if model.canShowInboxDecision(item) {
                        InboxDecisionSection(model: model, item: item)
                    }
                }
                .font(.callout)
                .foregroundStyle(.secondary)
                .padding(.vertical, 4)
            }
            .listStyle(.sidebar)
            .accessibilityLabel("Latest Checks")
        }
    }
}

private struct InboxDecisionSection: View {
    let model: AppModel
    let item: InboxItem

    var body: some View {
        let state = model.inboxDecision(for: item)
        VStack(alignment: .leading, spacing: 8) {
            Button(state == .idle ? "Show Decision Brief" : "Hide Decision Brief") {
                if state == .idle {
                    model.showInboxDecision(item)
                } else {
                    model.hideInboxDecision()
                }
            }
            .accessibilityValue(state == .idle ? "Collapsed" : "Expanded")
            if state != .idle {
                Divider()
                content(state)
            }
        }
        .buttonStyle(.bordered)
        .controlSize(.small)
    }

    @ViewBuilder private func content(_ state: Loadable<DecisionBrief?>) -> some View {
        switch state {
        case .idle:
            EmptyView()
        case .loading:
            ProgressView("Loading decision brief…")
        case .loaded(nil):
            Text("No decision brief is available for this run.")
        case .loaded(let brief?):
            VStack(alignment: .leading, spacing: 8) {
                field("Finding", brief.finding)
                field("Evidence", brief.evidence)
                field("Recommendation", brief.recommendation)
                field("Alternative", brief.alternative)
            }
            .textSelection(.enabled)
        case .failed(let reason):
            Label {
                Text("Could not load decision brief: \(reason)")
                    .textSelection(.enabled)
            } icon: {
                Image(systemName: "exclamationmark.triangle")
            }
        }
    }

    private func field(_ title: String, _ value: String) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(title).fontWeight(.semibold).accessibilityAddTraits(.isHeader)
            Text(verbatim: value).foregroundStyle(.primary)
        }
    }
}
