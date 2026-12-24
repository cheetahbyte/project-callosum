import CallosumKit
import SwiftUI

/// The working row of a reply. Its status and elapsed time stay visible;
/// expanding it shows what the run is doing without affecting it.
struct LiveReplyWork: View {
    let work: ReplyWork
    var answer = ""
    var stopping = false
    /// Set where no composer offers Stop.
    var stop: (() -> Void)?
    @State private var expanded = false

    var body: some View {
        HStack(alignment: .top, spacing: 12) {
            DisclosureGroup(isExpanded: $expanded) {
                ReplyWorkDetails(work: work).padding(.top, 8)
            } label: {
                TimelineView(.periodic(from: work.started, by: 1)) { context in
                    HStack(spacing: 6) {
                        TranscriptWorking(title: stopping ? "Stopping…" : work.status(answer))
                        Text(Self.duration(context.date.timeIntervalSince(work.started)))
                            .font(.callout).monospacedDigit().foregroundStyle(.secondary)
                    }
                }
            }
            .disclosureGroupStyle(ReplyWorkDisclosure(hint: "Shows the current command, its output and recent activity"))
            if let stop {
                Button("Stop", action: stop).controlSize(.small).disabled(stopping)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    static func duration(_ interval: TimeInterval) -> String {
        let seconds = max(0, Int(interval))
        return switch seconds {
        case ..<60: "\(seconds)s"
        case ..<3600: "\(seconds / 60)m \(seconds % 60)s"
        default: "\(seconds / 3600)h \(seconds % 3600 / 60)m"
        }
    }
}

func activityIcon(_ tool: String) -> String {
    switch tool {
    case "read", "computer_read": "doc.text"
    case "grep", "find", "list": "magnifyingglass"
    case "edit", "write", "computer_edit": "pencil"
    default: "terminal"
    }
}

struct ReplyWorkDetails: View {
    let work: ReplyWork
    private static let shown = 8
    @State private var showsAll = false

    var body: some View {
        let hidden = showsAll ? 0 : max(0, work.operations.count - Self.shown)
        VStack(alignment: .leading, spacing: 10) {
            if hidden > 0 {
                Button("Show \(hidden) Earlier") { showsAll = true }.buttonStyle(.link)
            } else if work.omittedOperations > 0 {
                Text("\(work.omittedOperations) earlier operations not shown")
            }
            ForEach(work.operations.dropFirst(hidden)) { WorkOperationRow(operation: $0) }
            if work.requests > 0 || work.usage != nil { Text(Self.modelUse(work)).monospacedDigit() }
        }
        .font(.callout)
        .foregroundStyle(.secondary)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    static func modelUse(_ work: ReplyWork) -> String {
        let requests = work.requests == 0 ? "Model requests not reported" : "\(work.requests) model request\(work.requests == 1 ? "" : "s")"
        guard let usage = work.usage else { return requests + " · Token usage not reported" }
        // Input counts are split by cache use; people expect the whole.
        let input = usage.input + usage.cacheRead + usage.cacheWrite
        return requests + " · \(work.usageIsPartial ? "at least " : "")\(input.formatted()) tokens in, \(usage.output.formatted()) out"
    }
}

private struct WorkOperationRow: View {
    let operation: WorkOperation
    /// Nil until the user chooses: running and failed commands show their output.
    @State private var chosen: Bool?

    private var hasOutput: Bool { !operation.stdout.isEmpty || !operation.stderr.isEmpty }
    private var showsOutput: Bool { chosen ?? (operation.isRunning || operation.state == .failed) }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Image(systemName: icon).frame(width: 16).accessibilityLabel(stateName)
                VStack(alignment: .leading, spacing: 3) {
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Text(title).foregroundStyle(operation.isRunning ? .primary : .secondary)
                        if let problem = operation.problem { Text(problem) }
                        elapsed
                    }
                    if let command = operation.command {
                        Text(command)
                            .font(.callout.monospaced())
                            .foregroundStyle(.primary)
                            .lineLimit(operation.isRunning ? 6 : 2)
                            .textSelection(.enabled)
                            .help(operation.cwd.map { "In \($0)" } ?? "In the project folder")
                    }
                    if hasOutput {
                        Button(showsOutput ? "Hide Output" : "Show Output") { chosen = !showsOutput }.buttonStyle(.link)
                    } else if operation.isRunning, operation.command != nil {
                        Text("No output yet")
                    }
                }
            }
            if hasOutput, showsOutput {
                VStack(alignment: .leading, spacing: 6) {
                    if operation.isTruncated { Text("Showing the latest output").font(.caption) }
                    OutputPreview(name: "Output", text: operation.stdout)
                    OutputPreview(name: "Error output", text: operation.stderr)
                }
                .padding(.leading, 24)
            }
        }
    }

    private var title: String {
        let label = operation.tool == "code" ? "Running a script" : operation.label
        let target = operation.path.map { $0 == "." ? "" : " · \($0)" } ?? ""
        return (operation.isDelegated ? "Delegated · " : "") + label + target
    }

    @ViewBuilder private var elapsed: some View {
        if operation.isRunning {
            TimelineView(.periodic(from: operation.started, by: 1)) { context in
                Text(LiveReplyWork.duration(context.date.timeIntervalSince(operation.started))).monospacedDigit()
            }
        } else if let elapsed = operation.elapsed {
            Text(elapsed < 1 ? "<1s" : LiveReplyWork.duration(elapsed)).monospacedDigit()
        }
    }

    private var icon: String {
        switch operation.state {
        case .running, .succeeded: activityIcon(operation.tool)
        case .failed: "exclamationmark.triangle"
        case .cancelled: "stop.circle"
        case .unconfirmed: "questionmark.circle"
        }
    }

    private var stateName: String {
        switch operation.state {
        case .running: "Running"
        case .succeeded: "Finished"
        case .failed: "Failed"
        case .cancelled: "Stopped"
        case .unconfirmed: "Outcome unknown"
        }
    }
}

private struct OutputPreview: View {
    let name: String
    let text: String

    var body: some View {
        if !text.isEmpty {
            ScrollView {
                Text(text.trimmingCharacters(in: .newlines))
                    .font(.caption.monospaced())
                    .foregroundStyle(.primary)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(8)
            }
            .defaultScrollAnchor(.bottom)
            .frame(maxHeight: 160)
            .fixedSize(horizontal: false, vertical: true)
            .background(.quaternary.opacity(0.5), in: .rect(cornerRadius: 6))
            .accessibilityElement(children: .contain)
            .accessibilityLabel(name)
        }
    }
}
