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
                    .font(.body.monospaced())
                    .onSubmit(open)
                Button("Open", action: open)
                    .disabled(entry.trimmingCharacters(in: .whitespaces).isEmpty)
            }
            .padding(10)
            Divider()
            timeline
        }
    }

    @ViewBuilder private var timeline: some View {
        if model.callosum == nil {
            CallosumMissingView()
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
                        if let session = model.followUp, session.runID == run.runID {
                            SessionDiagnostics(session: session)
                        }
                        if let hosted = model.hostedRuns.first(where: { $0.runID == run.runID }), !hosted.tools.isEmpty {
                            TranscriptDetails(title: "Tool Details") {
                                ForEach(hosted.tools, id: \.operationID) { tool in
                                    Text([tool.name, tool.phase, tool.outcome, tool.changedPath]
                                        .compactMap { $0 }.joined(separator: " · "))
                                }
                            }
                        }
                    }
                    if timeline.truncated {
                        Text("Older runs are not listed.").font(.caption).foregroundStyle(.secondary)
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

private struct TimelineRow: View {
    let run: TimelineRun
    let openConversation: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 6) {
                Badge(text: status)
                if run.unknown > 0 { EffectUnknownBadge() }
                if !run.tools { Badge(text: "text-only") }
                if !run.sideKind.isEmpty { Badge(text: run.sideKind.replacingOccurrences(of: "_", with: " ")) }
                if !run.delegatedBy.isEmpty { Badge(text: "delegated") }
                Spacer()
                Text(run.startedAt, format: .relative(presentation: .named))
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
                    .help(run.startedAt.formatted(date: .abbreviated, time: .standard))
            }
            Text(run.runID)
                .font(.body.monospaced())
                .lineLimit(1)
                .truncationMode(.middle)
            HStack(spacing: 6) {
                Button(action: openConversation) {
                    Label(shortHash(run.conversationID), systemImage: "bubble.left")
                        .font(.caption.monospaced())
                }
                .buttonStyle(.link)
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

    private var changes: String {
        let count = run.changes.formatted()
        let more = run.changes > run.paths.count ? ", \u{2026}" : ""
        return "\(count) \(run.changes == 1 ? "change" : "changes"): \(run.paths.joined(separator: ", "))\(more)"
    }
}
