import CallosumKit
import SwiftUI

/// The saved runs of the checkout across its conversations, from the
/// command's history. A run ID can still be entered to open a run directly.
struct ActivityList: View {
    let model: AppModel
    @State private var entry = ""

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 6) {
                TextField("Run ID", text: $entry)
                    .textFieldStyle(.roundedBorder)
                    .font(.callout.monospaced())
                    .onSubmit(open)
                Button("Open", action: open)
                    .accessibilityLabel("Open Run")
                    .disabled(enteredRunID.isEmpty)
            }
            .controlSize(.small)
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
            Divider()
            timeline
        }
    }

    @ViewBuilder private var timeline: some View {
        if model.callosum == nil {
            CallosumMissingView(model: model)
        } else {
            switch model.timeline {
            case .idle, .loading:
                LoadingView(title: "Loading activity\u{2026}")
            case .failed(let message):
                FailureView(title: "Could Not Load Activity", message: message) { model.reloadTimeline() }
            case .loaded(let timeline) where timeline.runs.isEmpty:
                ContentUnavailableView("No Saved Runs", systemImage: "clock.arrow.circlepath",
                                       description: Text("Runs in this checkout appear here, whichever conversation they belong to."))
            case .loaded(let timeline):
                List(selection: detailSelection(model)) {
                    ForEach(timeline.runs) { run in
                        TimelineRow(run: run) { model.openConversation(run.conversationID) }
                            .tag(Detail.run(run.runID))
                    }
                }
                .listStyle(.plain)
                .accessibilityLabel("Saved Runs")
                if timeline.truncated {
                    Divider()
                    Text("Older runs are not listed.")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, 12)
                        .padding(.vertical, 6)
                }
            }
        }
    }

    private var enteredRunID: String {
        entry.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private func open() {
        let id = enteredRunID
        guard !id.isEmpty else { return }
        model.openRun(id)
        entry = ""
    }
}

private struct TimelineRow: View {
    let run: TimelineRun
    let openConversation: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 6) {
                Text(status)
                    .font(.caption.weight(.semibold))
                Spacer(minLength: 0)
                Text(run.startedAt, format: .relative(presentation: .named))
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
                    .lineLimit(1)
                    .help(run.startedAt.formatted(date: .abbreviated, time: .standard))
            }
            Text(run.runID)
                .font(.callout.monospaced())
                .lineLimit(1)
                .truncationMode(.middle)
                .help(run.runID)
                .accessibilityLabel("Run \(run.runID)")
            if run.unknown > 0 { EffectUnknownBadge() }
            if !attributes.isEmpty {
                Text(attributes.joined(separator: " · "))
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 6) {
                Button(action: openConversation) {
                    Label(shortHash(run.conversationID), systemImage: "bubble.left")
                        .font(.caption.monospaced())
                }
                .buttonStyle(.link)
                .fixedSize()
                .accessibilityLabel("Open Conversation")
                .accessibilityValue(run.conversationID)
                .help("Open conversation \(run.conversationID)")
                if run.changes > 0 {
                    Text(changes)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .help(run.paths.joined(separator: "\n"))
                }
            }
        }
        .padding(.vertical, 2)
    }

    /// What the run's record says. A run without an outcome is shown as
    /// such, neither as a failure nor as a success.
    private var status: String {
        if run.isUnfinished { return run.live ? "live" : "unfinished" }
        return run.status
    }

    private var attributes: [String] {
        var values: [String] = []
        if !run.tools { values.append("Text-only") }
        if !run.sideKind.isEmpty { values.append(run.sideKind.replacingOccurrences(of: "_", with: " ")) }
        if !run.delegatedBy.isEmpty { values.append("Delegated") }
        return values
    }

    private var changes: String {
        let count = run.changes.formatted()
        let more = run.changes > run.paths.count ? ", \u{2026}" : ""
        return "\(count) \(run.changes == 1 ? "change" : "changes"): \(run.paths.joined(separator: ", "))\(more)"
    }
}
