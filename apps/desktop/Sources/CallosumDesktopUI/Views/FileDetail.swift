import CallosumKit
import SwiftUI

struct FileDetail: View {
    let model: AppModel
    let path: String

    var body: some View {
        Group {
            if let file = model.selectedFile {
                VStack(alignment: .leading, spacing: 16) {
                    runs.padding(.horizontal, 4)
                    VStack(alignment: .leading, spacing: 0) {
                        header(file)
                        Divider()
                        DiffView(diff: file.diff)
                    }
                    .modifier(DetailBox())
                }
                .padding([.horizontal, .bottom], 20)
                .padding(.top, 8)
            } else {
                ContentUnavailableView("File Not in Review", systemImage: "doc.questionmark",
                                       description: Text("\(path) is not among the checkout's current changes."))
            }
        }
    }

    private func header(_ file: ReviewFile) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text(file.path).font(.system(size: 12, weight: .semibold, design: .monospaced)).textSelection(.enabled).lineLimit(2).truncationMode(.head)
            Badge(text: file.status)
            if file.truncated {
                Label("truncated", systemImage: "scissors")
                    .font(.caption.weight(.medium))
                    .foregroundStyle(.secondary)
                    .help("The review helper cut this diff.")
            }
            Spacer()
            if case .loaded(.ready(let snapshot)) = model.review {
                Text("\(snapshot.branch.isEmpty ? "detached" : snapshot.branch) @ \(shortHash(snapshot.head))")
                    .font(.system(size: 11, design: .monospaced))
                    .foregroundStyle(.secondary)
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
    }

    @ViewBuilder private var runs: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("Runs That Changed This File").font(.subheadline.weight(.semibold))
            if model.callosum == nil {
                Text("callosum was not found; set its path in Settings.").foregroundStyle(.secondary)
            } else {
                switch model.fileRuns {
                case .idle, .loading:
                    HStack(spacing: 6) {
                        ProgressView().controlSize(.small)
                        Text("Looking up runs\u{2026}").foregroundStyle(.secondary)
                    }
                case .failed(let message):
                    Text(message).font(.callout.monospaced()).foregroundStyle(.secondary).textSelection(.enabled).lineLimit(4)
                case .loaded(let history):
                    if history.isEmpty {
                        Text("No recorded run changed this file.").foregroundStyle(.secondary)
                    }
                    ForEach(history) { entry in
                        HStack(alignment: .firstTextBaseline, spacing: 8) {
                            Button(entry.runID) { model.openRun(entry.runID) }
                                .buttonStyle(.link)
                                .monospaced()
                                .help("Open this run")
                            Badge(text: entry.created ? "created" : "modified")
                            Text(entry.conversationID).font(.caption.monospaced()).foregroundStyle(.secondary)
                            Spacer()
                            Text(entry.at, format: .relative(presentation: .named))
                                .font(.caption).foregroundStyle(.secondary).monospacedDigit()
                        }
                    }
                }
            }
        }
    }
}

private struct DiffView: View {
    let diff: String

    private var lines: [String] {
        var lines = diff.components(separatedBy: "\n")
        if lines.last == "" { lines.removeLast() }
        return lines
    }

    var body: some View {
        if diff.isEmpty {
            ContentUnavailableView("No Diff", systemImage: "doc.plaintext",
                                   description: Text("The review helper reported no textual diff for this file."))
        } else {
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 0) {
                    ForEach(Array(lines.enumerated()), id: \.offset) { _, line in
                        Text(line.isEmpty ? " " : line)
                            .font(.system(size: 12, design: .monospaced))
                            .padding(.vertical, 1.5)
                            .foregroundStyle(Self.foreground(line))
                            .padding(.horizontal, 12)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(Self.tint(line), in: Rectangle())
                    }
                }
                .textSelection(.enabled)
                .padding(.vertical, 8)
            }
        }
    }

    private static func tint(_ line: String) -> Color {
        if line.hasPrefix("+") && !line.hasPrefix("+++") { return .green.opacity(0.14) }
        if line.hasPrefix("-") && !line.hasPrefix("---") { return .red.opacity(0.12) }
        return .clear
    }

    private static func foreground(_ line: String) -> HierarchicalShapeStyle {
        line.hasPrefix("@@") || line.hasPrefix("\\") || line.hasPrefix("+++") || line.hasPrefix("---")
            || line.hasPrefix("diff ") || line.hasPrefix("index ") ? .secondary : .primary
    }
}
