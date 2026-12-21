import CallosumKit
import Foundation

/// Text isn't known to be terminal until the model stops requesting tools.
/// Keep the transport intact; only the presentation uses these boundaries.
struct ReplyWork: Equatable, Sendable {
    private var started = Date()
    private(set) var elapsedMS: Int64?
    private(set) var tools: [String] = []
    private var offset = 0
    private var latestTool: String?
    var commentaryEnds: [Int]?

    mutating func finish() {
        elapsedMS = Int64(Date().timeIntervalSince(started) * 1000)
    }

    mutating func advance(after text: String, tool: String? = nil) {
        offset = text.utf8.count
        if let tool {
            latestTool = tool
            if !tools.contains(tool) { tools.append(tool) }
        }
    }

    mutating func replaceSnapshot(_ text: String) {
        offset = text.utf8.count
        latestTool = nil
    }

    func status(_ text: String) -> String {
        let bytes = text.utf8
        let start = bytes.index(bytes.startIndex, offsetBy: min(offset, bytes.count))
        let recent = bytes[start...].suffix(400)
        // Never start a preview in the middle of a long line.
        let preview = String(decoding: recent, as: UTF8.self)
        let lines = preview.split(omittingEmptySubsequences: false, whereSeparator: \.isNewline)
        for line in lines.dropFirst(recent.startIndex == start ? 0 : 1).reversed() {
            let update = line.trimmingCharacters(in: .whitespaces)
            guard update.count >= 4, update.first?.isLetter == true,
                  update.range(of: #"(?i)(\b(run|request|operation|conversation|state|phase|calls|tools?|tool_calls|outcome)(?:_id)?=|\b[\da-f]{16,}\b|\b[\da-f]{8}-[\da-f]{4}-|^(callosum:|debug:|trace:|error:|info:|warning:|fatal:)|\b(call|run|req|op)_[a-z0-9_-]+|\b\d+ tool calls?\b)"#, options: .regularExpression) == nil else { continue }
            return update
        }
        return latestTool.map(Self.label) ?? "Working…"
    }

    static func label(_ name: String) -> String {
        switch name {
        case "list", "find", "grep": "Searching the workspace"
        case "read": "Reading files"
        case "write", "edit": "Editing files"
        case "shell", "code": "Running commands"
        case "delegate": "Coordinating work"
        default: "Using tools"
        }
    }
}

extension FollowUpSession {
    mutating func record(_ progress: CallosumKit.Progress) {
        lines.append(.progress(progress))
        switch progress.kind {
        case .operation: work.advance(after: answer, tool: progress.fields["tool"])
        case .request: work.advance(after: answer)
        case .summary:
            if let raw = progress.fields["commentary_ends"] {
                work.commentaryEnds = try? JSONDecoder().decode([Int].self, from: Data(raw.utf8))
            }
        default: break
        }
    }
}

struct TranscriptAnswer {
    let final: String
    let updates: [String]
    let title: String

    init(_ text: String, ends: [Int]?, tools: [String], elapsedMS: Int64?) {
        let parts = Self.split(text, ends: ends ?? [])
        final = parts.final
        var items = parts.commentary
        for label in tools.map(ReplyWork.label) where !items.contains(label) { items.append(label) }
        updates = items
        if let ms = elapsedMS, ms >= 0 {
            let seconds = ms / 1000
            let duration = seconds < 1 ? "<1s" : seconds < 60 ? "\(seconds)s" : "\(seconds / 60)m \(seconds % 60)s"
            title = "Worked for \(duration)"
        } else {
            title = "Activity"
        }
    }

    init(saved: Turn?, text: String = "", ends: [Int]? = nil, tools: [String] = [], elapsedMS: Int64? = nil) {
        let recorded = saved.flatMap { $0.answer.isEmpty ? nil : $0 }
        self.init(recorded?.answer ?? text, ends: recorded?.commentaryEnds ?? ends,
                  tools: saved?.activity ?? tools, elapsedMS: saved?.elapsedMS ?? elapsedMS)
    }

    // Invalid metadata must never hide or corrupt an answer.
    private static func split(_ text: String, ends: [Int]) -> (commentary: [String], final: String) {
        guard !ends.isEmpty else { return ([], text) }
        let bytes = text.utf8
        var start = 0
        var items: [String] = []
        for end in ends {
            guard end > start, end <= bytes.count else { return ([], text) }
            let segment = bytes.dropFirst(start).prefix(end - start)
            guard let item = String(bytes: segment, encoding: .utf8) else { return ([], text) }
            items.append(item)
            start = end
        }
        return (items, String(decoding: bytes.dropFirst(start), as: UTF8.self))
    }
}
