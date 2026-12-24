import Foundation

/// A running follow-up. Its `events` end with `.exit`.
public typealias FollowUp = RunningProcess<FollowUpEvent>

extension RunningProcess where Event == FollowUpEvent {
    /// Interrupts the follow-up with SIGINT so the command records
    /// cancellation; it is terminated only if it has not exited after 10 s.
    public func stop() { interrupt() }

    /// Ends a host-backed command’s observation without an interrupt.
    public func detach() { terminate() }
}

/// An event of a follow-up.
public enum FollowUpEvent: Sendable, Equatable {
    /// A chunk of the streamed answer (stdout).
    case answer(String)
    /// A recognized stderr line.
    case progress(Progress)
    /// A private live preview; never keep it with the lines or log it.
    case activity(RunActivity)
    /// A stderr line that was not recognized, verbatim.
    case stderr(String)
    /// The exit status: 0 completed, 130 cancelled, otherwise failed; 128
    /// plus the signal number when signalled.
    case exit(Int32)

    init(_ event: ProcessEvent) {
        switch event {
        case .stdout(let text): self = .answer(text)
        case .stderr(let line) where line.hasPrefix(RunActivity.prefix):
            // A preview this version cannot read is still private.
            self = RunActivity(line: line).map(Self.activity) ?? .stderr("A live activity update could not be read.")
        case .stderr(let line): self = Progress(line).map(Self.progress) ?? .stderr(line)
        case .exit(let status): self = .exit(status)
        }
    }
}

/// A progress line the command printed on stderr.
public struct Progress: Sendable, Equatable {
    public enum Kind: String, Sendable {
        /// `conversation=ID run=ID`: the turn was accepted.
        case accepted
        /// `project_session=ID run=ID source_run=ID`: separate work was accepted.
        case projectSession
        /// `project_session_end=OUTCOME run=ID source_run=ID`: separate work settled.
        case projectSessionEnd
        /// `follows=RUN_ID`.
        case follows
        /// `run=ID request=ID initiator=... model=...`: the run started.
        case started
        /// `request=ID number=N`.
        case request
        /// `request=ID operation=ID tool=NAME phase=...`.
        case operation
        /// `state=STATE`.
        case state
        /// `run=ID outcome=...`: the final summary.
        case summary
        /// A `callosum:` message, such as a recovery or unknown-effect
        /// notice or an error; also an unconfirmed operation's notice.
        case notice
    }

    public var kind: Kind
    /// The line's `key=value` fields; empty for a `callosum:` notice.
    public var fields: [String: String]
    /// The line exactly as printed.
    public var line: String

    public var runID: String? { fields["run"] }

    /// The registered checkout of a worktree start. An unreadable path is never used.
    public var checkout: String? {
        guard kind == .accepted, let encoded = fields["checkout_b64"], let bytes = Data(base64Encoded: encoded),
              let path = String(data: bytes, encoding: .utf8), path.hasPrefix("/"), !path.contains("\0") else { return nil }
        return path
    }

    init?(_ line: String) {
        self.line = line
        if line.hasPrefix("callosum:") {
            kind = .notice
            fields = [:]
            return
        }
        guard let parsed = Fields(line), parsed.words.isEmpty || line.hasPrefix("operation="), let first = parsed.keys.first else { return nil }
        let keys = Set(parsed.keys)
        switch first {
        case "conversation" where keys.contains("run"): kind = .accepted
        case "project_session" where keys.contains("run") && keys.contains("source_run"): kind = .projectSession
        case "project_session_end" where keys.contains("run") && keys.contains("source_run") &&
            ProjectSessionOutcome(rawValue: parsed["project_session_end"] ?? "") != nil: kind = .projectSessionEnd
        case "follows": kind = .follows
        case "run" where keys.contains("outcome"): kind = .summary
        case "run" where keys.contains("request"): kind = .started
        case "state": kind = .state
        case "request" where keys.contains("operation"): kind = .operation
        case "request" where keys.contains("number"): kind = .request
        // "operation=ID tool=NAME effect=unknown: confirmation could not be saved; ..."
        case "operation" where keys.contains("effect"): kind = .notice
        default: return nil
        }
        fields = parsed.values
    }
}
