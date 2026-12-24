import CallosumKit
import Foundation

/// Text isn't known to be terminal until the model stops requesting tools.
/// Keep the transport intact; only the presentation uses these boundaries.
struct ReplyWork: Equatable, Sendable {
    private(set) var started = Date()
    private(set) var elapsedMS: Int64?
    private(set) var tools: [String] = []
    private var offset = 0
    private var latestTool: String?
    var commentaryEnds: [Int]?

    /// The latest operations, oldest first, also those of delegated runs.
    private(set) var operations: [WorkOperation] = []
    /// Earlier operations no longer kept.
    private(set) var omittedOperations = 0
    /// Whether the run waits for a model, a tool or other work.
    var phase: String?
    private var totals: [String: RunActivity] = [:]
    private var requestsStarted = 0
    static let operationLimit = 40

    /// Model requests started, including delegated runs. Zero is unknown.
    var requests: Int { totals.isEmpty ? requestsStarted : totals.values.reduce(0) { $0 + ($1.requests ?? 0) } }

    /// Tokens the provider reported so far; nil when it reported none.
    var usage: RunActivity.Usage? {
        totals.values.compactMap(\.usage).reduce(nil) { sum, usage in
            .init(input: (sum?.input ?? 0) + usage.input, output: (sum?.output ?? 0) + usage.output,
                  cacheRead: (sum?.cacheRead ?? 0) + usage.cacheRead, cacheWrite: (sum?.cacheWrite ?? 0) + usage.cacheWrite)
        }
    }

    /// Some replies reported no usage, so `usage` is a lower bound.
    var usageIsPartial: Bool { totals.values.contains { $0.usagePartial == true || ($0.usage == nil && usage != nil) } }

    var runningOperation: WorkOperation? { operations.last(where: \.isRunning) }

    mutating func noteRequest(number: Int?) { requestsStarted = number ?? requestsStarted + 1 }

    /// Applies a preview of `root` or of work delegated below it, never of another run.
    mutating func apply(_ activity: RunActivity, root: String?, now: Date = Date()) {
        let run = activity.run ?? ""
        if let root, run != root {
            guard let parent = activity.parentRun, parent == root || delegated.contains(parent) else { return }
            delegated.insert(run)
        }
        guard let operation = activity.operation else {
            totals[run] = activity
            return
        }
        update(operation.id, tool: operation.tool, now: now) {
            $0.isDelegated = activity.parentRun != nil
            $0.action = operation.action ?? $0.action
            $0.command = operation.command ?? $0.command
            $0.cwd = operation.cwd ?? $0.cwd
            $0.path = operation.path ?? $0.path
            $0.stdout = operation.stdout ?? ""
            $0.stderr = operation.stderr ?? ""
            $0.isTruncated = operation.truncated ?? false
            $0.settle(phase: operation.phase, outcome: operation.outcome, elapsedMS: operation.elapsedMS,
                      shellStatus: operation.shellStatus, exitCode: operation.exitCode, now: now)
        }
    }

    /// Applies what every version reports, without a preview.
    mutating func apply(operation id: String, tool: String, phase: String, outcome: String?, path: String? = nil, elapsedMS: Int64? = nil,
                        shellStatus: String? = nil, exitCode: Int? = nil, now: Date = Date()) {
        update(id, tool: tool, now: now) {
            $0.path = $0.path ?? path
            $0.settle(phase: phase, outcome: outcome, elapsedMS: elapsedMS, shellStatus: shellStatus, exitCode: exitCode, now: now)
        }
    }

    private var delegated: Set<String> = []

    private mutating func update(_ id: String, tool: String, now: Date, _ change: (inout WorkOperation) -> Void) {
        if let index = operations.lastIndex(where: { $0.id == id }) {
            change(&operations[index])
            return
        }
        var operation = WorkOperation(id: id, tool: tool, started: now)
        change(&operation)
        operations.append(operation)
        if operations.count > Self.operationLimit {
            // Parallel delegated work can outlast many short operations.
            operations.remove(at: operations.firstIndex { !$0.isRunning } ?? 0)
            omittedOperations += 1
        }
    }

    /// Nothing more will be reported. An operation without an end has none
    /// that is known: it may have taken effect.
    mutating func finish() {
        for index in operations.indices where operations[index].isRunning { operations[index].state = .unconfirmed }
        phase = nil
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
        // The snapshot does not say which operations still run.
        operations.removeAll(where: \.isRunning)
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
        if let running = runningOperation { return running.label }
        switch phase {
        case "requesting" where !operations.isEmpty: return "Waiting for the model…"
        case "waiting": return "Waiting for Soma to restart…"
        case "streaming" where !operations.isEmpty: return "Thinking…"
        case "idle": return "Waiting for delegated work…"
        default: return latestTool.map(Self.label) ?? "Working…"
        }
    }

    static func label(_ name: String) -> String {
        switch name {
        case "list", "find", "grep": "Searching the workspace"
        case "read": "Reading files"
        case "write", "edit": "Editing files"
        case "shell", "code": "Running commands"
        case "delegate": "Coordinating work"
        case "computer_discover": "Finding paired computers"
        case "computer_list": "Listing remote files"
        case "computer_read": "Reading remote files"
        case "computer_edit": "Editing remote files"
        case "computer_shell": "Running a remote command"
        case "computer_transfer": "Transferring files"
        case TurnEvidence.tool: "Interacting with the remote desktop"
        default: "Using tools"
        }
    }
}

/// One tool operation of a reply. Previews are in memory only.
struct WorkOperation: Identifiable, Equatable, Sendable {
    enum State: Equatable, Sendable {
        case running, succeeded, failed, cancelled
        /// Its end was never reported.
        case unconfirmed
    }

    let id: String
    let tool: String
    var started: Date
    var state = State.running
    var elapsed: TimeInterval?
    var isDelegated = false
    var action: String?

    var label: String {
        guard tool == TurnEvidence.tool else { return ReplyWork.label(tool) }
        return switch action {
        case "apps": "Listing apps"
        case "launch": "Launching an app"
        case "windows": "Listing windows"
        case "inspect": "Inspecting a window"
        case "click": "Clicking a control"
        case "type": "Typing text"
        case "screenshot": "Taking a screenshot"
        default: ReplyWork.label(tool)
        }
    }
    var command: String?
    var cwd: String?
    var path: String?
    var stdout = ""
    var stderr = ""
    var isTruncated = false
    var exitCode: Int?
    var shellStatus: String?

    var isRunning: Bool { state == .running }

    /// Why it did not succeed, when known.
    var problem: String? {
        switch state {
        case .running, .succeeded: nil
        case .cancelled: "Stopped"
        case .unconfirmed: "Outcome unknown"
        case .failed:
            switch shellStatus {
            case "timeout": "Timed out"
            case "launch_failed": "Couldn’t start"
            default: exitCode.map { "Exit code \($0)" } ?? "Failed"
            }
        }
    }

    mutating func settle(phase: String, outcome: String?, elapsedMS: Int64?, shellStatus: String?, exitCode: Int?, now: Date) {
        // Ordinary progress and previews may cross; an end is final.
        guard isRunning else { return }
        if let elapsedMS, elapsedMS > 0 { started = now.addingTimeInterval(-Double(elapsedMS) / 1000) }
        guard phase == "finished" else { return }
        elapsed = now.timeIntervalSince(started)
        (self.shellStatus, self.exitCode) = (shellStatus, exitCode)
        state = switch outcome {
        case "ok": (exitCode ?? 0) == 0 ? .succeeded : .failed
        case "cancelled": .cancelled
        default: .failed
        }
    }
}

extension FollowUpSession {
    mutating func record(_ activity: RunActivity) { work.apply(activity, root: runID) }

    /// The runtime's safe reason why the reply did not finish; nil if it did
    /// or was stopped.
    var failureCause: String? {
        guard !isRunning, exitStatus != 0, exitStatus != 130 else { return nil }
        if let launchError { return launchError }
        let summary = lines.lastIndex { if case .progress(let progress) = $0 { progress.kind == .summary } else { false } }
        let notices = lines[(summary ?? lines.startIndex)...].compactMap { line -> String? in
            guard case .progress(let progress) = line, progress.line.hasPrefix("callosum: "),
                  // Reports about earlier runs, printed before this one starts.
                  !["callosum: recovered ", "callosum:   ", "callosum: earlier run ", "callosum: cannot recover "].contains(where: progress.line.hasPrefix)
            else { return nil }
            return String(progress.line.dropFirst("callosum: ".count))
        }
        if let cause = notices.last { return cause }
        return hasOutcome || runID == nil ? nil : "Callosum ended without reporting an outcome. The last operation may have taken effect."
    }

    mutating func record(_ progress: CallosumKit.Progress) {
        lines.append(.progress(progress))
        switch progress.kind {
        case .operation:
            work.advance(after: answer, tool: progress.fields["tool"])
            if let id = progress.fields["operation"], let tool = progress.fields["tool"] {
                work.apply(operation: id, tool: tool, phase: progress.fields["phase"] ?? "", outcome: progress.fields["outcome"],
                           path: progress.fields["changed"], shellStatus: progress.fields["shell_status"],
                           exitCode: progress.fields["exit_code"].flatMap(Int.init))
            }
        case .request:
            work.advance(after: answer)
            work.noteRequest(number: progress.fields["number"].flatMap(Int.init))
        case .state: work.phase = progress.fields["state"]
        case .summary:
            if let raw = progress.fields["commentary_ends"] {
                work.commentaryEnds = try? JSONDecoder().decode([Int].self, from: Data(raw.utf8))
            }
        default: break
        }
    }
}

private extension Turn.ActivitySummary {
    var descriptionForReply: String {
        let noun = switch (tool, action) {
        case ("computer_discover", _): "computer lookup"
        case ("computer_desktop", "apps"): "app lookup"
        case ("computer_desktop", "launch"): "app launch"
        case ("computer_desktop", "windows"): "window lookup"
        case ("computer_desktop", "inspect"): "window inspection"
        case ("computer_desktop", "click"): "click"
        case ("computer_desktop", "type"): "text entry"
        case ("computer_desktop", "screenshot"): "screenshot"
        case ("computer_desktop", _): "desktop action"
        case ("computer_list", _): "remote directory listing"
        case ("computer_read", _): "remote file read"
        case ("computer_edit", _): "remote file edit"
        case ("computer_shell", _): "remote command"
        case ("computer_transfer", _): "file transfer"
        case ("shell", _): "command"
        case ("read", _): "file read"
        case ("write", _): "file write"
        case ("edit", _): "file edit"
        case ("list", _): "directory listing"
        case ("find", _): "file search"
        case ("grep", _): "text search"
        case ("code", _): "script"
        case ("delegate", _): "delegation"
        case ("mcp_call", _): "integration call"
        default: "tool call"
        }
        var line = "\(count) \(noun)"
        if count != 1 {
            switch noun {
            case "text entry": line = "\(count) text entries"
            case "app launch", "file search", "text search": line += "es"
            default: line += "s"
            }
        }
        if let failed, failed > 0 { line += " · \(failed) failed" }
        if let unknown, unknown > 0 { line += " · \(unknown) \(unknown == 1 ? "outcome" : "outcomes") unknown" }
        return line
    }
}

struct TranscriptAnswer {
    let final: String
    let updates: [String]
    let commentary: [String]
    let title: String
    /// The tools the reply used.
    let tools: [String]

    init(_ text: String, ends: [Int]?, tools: [String], elapsedMS: Int64?, summary: [Turn.ActivitySummary]? = nil) {
        self.tools = tools
        let parts = Self.split(text, ends: ends ?? [])
        final = parts.final
        commentary = parts.commentary
        if let summary, !summary.isEmpty {
            updates = commentary + summary.map(\.descriptionForReply)
        } else {
            var items = commentary
            for label in tools.map(ReplyWork.label) where !items.contains(label) { items.append(label) }
            updates = items
        }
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
                  tools: saved?.activity ?? tools, elapsedMS: saved?.elapsedMS ?? elapsedMS, summary: saved?.activitySummary)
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
