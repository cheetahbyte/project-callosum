import CallosumKit
import Foundation

/// The state of something the app asks the command for.
public enum Loadable<Value> {
    case idle
    case loading
    case loaded(Value)
    /// A user-facing message explaining why the value could not be loaded.
    case failed(String)

    public var value: Value? {
        if case .loaded(let value) = self { value } else { nil }
    }
}

extension Loadable: Equatable where Value: Equatable {}
extension Loadable: Sendable where Value: Sendable {}

/// What the inspector beside the conversation lists for the selected checkout.
public enum InspectorTab: String, CaseIterable, Identifiable, Sendable {
    case review, activity, inbox

    public var id: String { rawValue }

    public var title: String {
        switch self {
        case .review: "Review"
        case .activity: "Activity"
        case .inbox: "Inbox"
        }
    }
}

/// One composer: a conversation, or a new one (nil), in a checkout.
public struct ComposerKey: Hashable, Sendable {
    public let checkout: String
    public let conversation: String?

    public init(checkout: String, conversation: String?) {
        self.checkout = checkout
        self.conversation = conversation
    }
}

/// Conversations last updated in the same period, newest first.
public struct RecentGroup: Equatable, Sendable {
    public let title: String
    public let conversations: [ConversationSummary]

    /// Groups `conversations` into Today, Yesterday, Previous 7 Days,
    /// Previous 30 Days and Older, relative to `now`, dropping empty groups.
    /// A time after `now` counts as today.
    public static func group(_ conversations: [ConversationSummary], now: Date, calendar: Calendar) -> [RecentGroup] {
        group(conversations, updated: \.updated, now: now, calendar: calendar).map { RecentGroup(title: $0.title, conversations: $0.items) }
    }

    static func group<Item>(_ items: [Item], updated: (Item) -> Date, now: Date, calendar: Calendar) -> [(title: String, items: [Item])] {
        let today = calendar.startOfDay(for: now)
        let titles = ["Today", "Yesterday", "Previous 7 Days", "Previous 30 Days", "Older"]
        var buckets = Array(repeating: [Item](), count: titles.count)
        // Stable: equal times keep the command's order.
        let sorted = items.enumerated().sorted {
            let (first, second) = (updated($0.element), updated($1.element))
            return first != second ? first > second : $0.offset < $1.offset
        }.map(\.element)
        for item in sorted {
            let day = calendar.startOfDay(for: updated(item))
            let days = calendar.dateComponents([.day], from: day, to: today).day ?? 0
            let bucket = switch days {
            case ...0: 0
            case 1: 1
            case 2...7: 2
            case 8...30: 3
            default: 4
            }
            buckets[bucket].append(item)
        }
        return zip(titles, buckets).filter { !$0.1.isEmpty }.map { (title: $0.0, items: $0.1) }
    }
}

/// What the detail column shows.
public enum Detail: Hashable, Sendable {
    case conversation(String)
    case run(String)
    /// A changed file of the review, by path.
    case file(String)
    /// The composer for a new conversation in the selected checkout.
    case newConversation
}

/// Immutable snapshot of the message at send time.
struct ComposerMessage: Sendable {
    /// The conversation to continue, or nil to start a new one.
    public let conversationID: String?
    /// The exact checkout path the command will run in.
    public let checkout: String
    let draft: String
    let message: SkillCommand.Message
    var text: String { message.text }
    var attachments: [URL] = []
    /// What to request for this turn, captured with the message.
    public let modelChoice: TurnModelChoice
}

/// A follow-up the app started, with what it streamed so far.
public struct FollowUpSession: Equatable, Sendable {
    /// A stderr line of the command.
    public enum Line: Equatable, Sendable {
        case progress(CallosumKit.Progress)
        /// A line the kit did not recognize, verbatim.
        case verbatim(String)

        public var text: String {
            switch self {
            case .progress(let progress): progress.line
            case .verbatim(let line): line
            }
        }

        public var style: LineStyle {
            if text.contains("effect=unknown") { return .unknownEffect }
            switch self {
            case .progress(let progress): return progress.kind == .notice ? .notice : .progress
            case .verbatim: return .verbatim
            }
        }
    }

    public enum LineStyle: Sendable {
        case progress
        /// A `callosum:` message: recovery, error or other notice.
        case notice
        /// An operation that may or may not have taken effect. Neither failure
        /// nor success.
        case unknownEffect
        case verbatim
    }

    /// The conversation continued, or for a start the one the command
    /// reported accepting; nil until then.
    public var conversationID: String?
    /// Whether this session starts a new conversation.
    public let isStart: Bool
    public internal(set) var checkout: String
    public let text: String
    /// Files sent with the text, from where the user attached them.
    var attachments: [URL] = []
    public var answer = ""
    var work = ReplyWork()
    public var lines: [Line] = []
    /// The first run ID the command reported.
    public var runID: String?
    /// The last `state=` the command reported.
    public var state: String?
    public var exitStatus: Int32?
    /// Why the command could not be started.
    public var launchError: String?
    public var stopRequested = false
    var steering: [String] = []
    var sendingSteering = false
    var steeringError: String?

    public var isRunning: Bool { exitStatus == nil && launchError == nil }

    /// Whether the command reported how the run ended, rather than just exiting.
    var hasOutcome: Bool {
        lines.contains { if case .progress(let progress) = $0 { progress.kind == .summary } else { false } }
    }

    /// The command's own messages: notices and unrecognized lines.
    public var messages: [String] {
        lines.filter { $0.style != .progress }.map(\.text)
    }
}

/// Formats a token count; a count the record does not have is not zero.
public func formatTokens(_ count: Int64?) -> String {
    count.map { $0.formatted() } ?? "\u{2014}"
}
