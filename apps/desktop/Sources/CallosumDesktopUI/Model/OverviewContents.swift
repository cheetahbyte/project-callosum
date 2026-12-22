import CallosumKit
import Foundation

/// Size of a checkout's uncommitted changes, counted from the review's diffs.
struct ChangeSummary: Equatable, Sendable {
    var added = 0
    var removed = 0
    /// Listed without contents, so their lines are not in `added`.
    var untracked = 0
    /// The review cut a diff, so the line counts are lower bounds.
    var truncated = false

    init(_ files: [ReviewFile]) {
        for file in files {
            if file.status == "??" { untracked += 1 }
            if file.truncated { truncated = true }
            var inHunk = false
            for line in file.diff.utf8.split(separator: UInt8(ascii: "\n")) {
                if line.starts(with: "@@".utf8) {
                    inHunk = true
                } else if line.starts(with: "diff --git".utf8) {
                    inHunk = false
                } else if inHunk, line.first == UInt8(ascii: "+") {
                    added += 1
                } else if inHunk, line.first == UInt8(ascii: "-") {
                    removed += 1
                }
            }
        }
    }
}

extension SavedSubagent {
    /// The delegate's name as words, or the first line of its brief if it has none.
    var label: String {
        if let name, !name.isEmpty { return name.replacingOccurrences(of: "-", with: " ").capitalized }
        let line = brief.split(whereSeparator: \.isNewline).lazy
            .map { $0.trimmingCharacters(in: .whitespaces) }.first { !$0.isEmpty }
        return line ?? "Subagent"
    }
}
