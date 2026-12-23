import CallosumKit
import Foundation

/// Whether a checkout has a reachable host.
public enum HostAvailability: Equatable, Sendable {
    case unknown
    case checking
    case available(HostInfo)
    /// No host serves the checkout; the message is safe to show.
    case unavailable(String)
    /// The app could not tell, for example because the bridge failed.
    case failed(String)

    public var host: HostInfo? {
        if case .available(let host) = self { host } else { nil }
    }
}

/// A run in a checkout's host that the app started or found. The app keeps
/// it in memory only; the host and the work history own the run.
public struct HostedRun: Identifiable, Equatable, Sendable {
    /// Where a start stands before the host reports the run.
    public enum Phase: Equatable, Sendable {
        /// The start is being sent.
        case sending
        /// The start may or may not have reached the host. It is never resent
        /// on its own: `retryHostedStart` resends it with the same request ID,
        /// which the host deduplicates.
        case uncertain(String)
        /// The start did not run: the host refused it with `code`, or with no
        /// code the bridge could not be launched. `conversation_busy` means
        /// the conversation has an active run to steer instead.
        case refused(code: HostErrorCode?, message: String)
        /// The host reported the run; see `status`.
        case accepted
    }

    /// Whether the app is following the run's events.
    public enum Connection: Equatable, Sendable {
        case idle
        case following
        /// Following again after the stream broke, from `cursor`.
        case reconnecting(attempt: Int)
        /// Not following; the run continues in the host. The message is safe
        /// to show. `reconnectHostedRun` tries again.
        case lost(String)
    }

    /// One steering message sent from the app.
    public struct SteeringMessage: Identifiable, Equatable, Sendable {
        public enum State: Equatable, Sendable {
            case sending
            case accepted(steeringID: String)
            case refused(String)
            /// May have reached the run; `retrySteering` resends it with the
            /// same request ID.
            case uncertain(String)
        }

        /// The request ID, stable across a retry.
        public let id: String
        public let text: String
        public var state: State
    }

    /// Stable for the session: the start's request ID, or for a run the app
    /// found in the host, its run ID.
    public let id: String
    /// The directory from which to contact the host that owns the run.
    var hostCheckout: String
    /// The actual workspace of the run, which can differ from its host's checkout.
    public var checkout: String { workspace ?? hostCheckout }
    var workspace: String?
    var originCheckout: String?
    var originProject: String?
    var options = ConversationStartOptions()
    /// The start's request ID; nil for a run the app found.
    public let requestID: String?
    /// The message the app sent; nil for a run the app found. In memory only.
    public let text: String?
    /// Immutable start options, also used if the user retries this request.
    let modelChoice: TurnModelChoice
    var skill: String?
    var attachments: [URL] = []
    /// A pending skill command stays in its original draft until admission.
    var skillDraft: String?
    /// Whether the app started it as a new conversation.
    public let isStart: Bool
    public var phase: Phase
    public var runID: String?
    public var conversationID: String?
    public var status: HostedStatus?
    /// The latest progress state, such as "streaming" or "running_tool".
    public var state: String?
    /// The answer so far, exact as of `cursor`.
    public var answer = ""
    var work = ReplyWork()
    /// The cursor of the last frame applied.
    public var cursor: UInt64?
    public var result: HostedResult?
    /// Payload-free tool activity, newest last.
    public var tools: [HostedEvent.Tool] = []
    public var steering: [SteeringMessage] = []
    public var connection: Connection = .idle
    public var stopRequested = false
    /// Read from the work history: the host held no live events.
    public var saved = false
    /// Live in another process; this host cannot follow or stop it.
    public var notOwned = false
    /// Why the last stop request failed.
    public var stopError: String?
    var diagnostics: [HostedDiagnostic] = []

    /// The host reported the run and it has not ended.
    public var isActive: Bool { phase == .accepted && status != .ended }
    public var hasEnded: Bool { status == .ended }
    public var canStop: Bool { isActive && runID != nil && !notOwned }
    public var canSteer: Bool { status == .active && runID != nil && !notOwned }
}
