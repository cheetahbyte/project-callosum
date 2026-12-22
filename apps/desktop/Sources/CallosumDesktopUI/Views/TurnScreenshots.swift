import AppKit
import CallosumKit
import SwiftUI

/// The screenshots a settled turn took on paired Computers. Nothing is read
/// until the user expands the row.
struct TurnScreenshots: View {
    let runID: String
    let source: EvidenceSource
    var startsExpanded = false

    /// Nil unless the turn used a desktop and its owner can still be asked.
    init?(runID: String?, tools: [String], source: EvidenceSource?) {
        guard let runID, !runID.isEmpty, let source, tools.contains(TurnEvidence.tool) else { return nil }
        self.runID = runID
        self.source = source
    }

    var body: some View {
        // Transcript rows are identified by position; the images belong to a run.
        ScreenshotsRow(runID: runID, source: source, expanded: startsExpanded).id(runID)
    }
}

private struct ScreenshotsRow: View {
    let runID: String
    let source: EvidenceSource
    @State private var evidence = TurnEvidence()
    @State var expanded: Bool
    @State private var attempt = 0

    private struct Reading: Equatable {
        let shown: Int
        let attempt: Int
    }

    var body: some View {
        DisclosureGroup(isExpanded: $expanded) {
            content
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.vertical, 8)
                .task(id: Reading(shown: evidence.shown, attempt: attempt)) { await evidence.load(runID: runID, from: source) }
        } label: {
            Text("Screenshots")
        }
        .disclosureGroupStyle(ReplyWorkDisclosure(hint: "Shows what this reply saw on a paired Computer"))
        .font(.callout)
        .foregroundStyle(.secondary)
    }

    @ViewBuilder private var content: some View {
        switch evidence.screenshots {
        case .idle, .loading:
            TranscriptWorking(title: "Loading screenshots…")
        case .failed(let reason):
            failure("Couldn’t load the screenshots.", reason)
        case .loaded(let list) where list.isEmpty:
            Text("This reply saved no screenshots.")
        case .loaded:
            VStack(alignment: .leading, spacing: 14) {
                if evidence.hidden > 0 {
                    Button("Show Earlier (\(evidence.hidden))") { evidence.showEarlier() }.buttonStyle(.link)
                }
                ForEach(evidence.visible) { item in
                    VStack(alignment: .leading, spacing: 5) {
                        Text(item.capturedAt.formatted(date: .abbreviated, time: .standard)).font(.caption).monospacedDigit()
                        image(item)
                    }
                }
            }
        }
    }

    @ViewBuilder private func image(_ item: Screenshot) -> some View {
        switch evidence.images[item.id] ?? .idle {
        case .idle, .loading:
            TranscriptWorking(title: "Loading…")
        case .failed(let reason):
            failure("Couldn’t load this screenshot.", reason)
        case .loaded(let data):
            if let picture = NSImage(data: data) {
                Image(nsImage: picture)
                    .resizable()
                    .scaledToFit()
                    .frame(maxWidth: picture.size.width, maxHeight: 480, alignment: .leading)
                    .accessibilityLabel("Screenshot taken \(item.capturedAt.formatted(date: .abbreviated, time: .standard))")
                    .contextMenu {
                        Button("Copy Image", systemImage: "doc.on.doc") {
                            NSPasteboard.general.clearContents()
                            NSPasteboard.general.setData(data, forType: .png)
                        }
                    }
            } else {
                Text("This screenshot can’t be displayed.")
            }
        }
    }

    private func failure(_ title: String, _ reason: String) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(title)
            Text(reason).font(.caption).textSelection(.enabled)
            Button("Try Again") { attempt += 1 }.buttonStyle(.link)
        }
    }
}
