import Foundation

/// The latest recorded trigger of one responsibility in the checkout.
public struct InboxItem: Sendable, Equatable, Decodable, Identifiable {
    public let assistantID: String
    public let assistantName: String
    public let responsibilityID: String
    public let triggerID: String
    public let triggered: Date
    public let runID: String
    public let conversationID: String
    public let outcome: String
    public let live: Bool

    public var id: String { triggerID }

    private enum CodingKeys: String, CodingKey {
        case assistantID = "assistant_id"
        case assistantName = "assistant_name"
        case responsibilityID = "responsibility_id"
        case triggerID = "trigger_id"
        case runID = "run_id"
        case conversationID = "conversation_id"
        case triggered, outcome, live
    }
}

private struct InboxView: Decodable { let items: [InboxItem] }

extension Callosum {
    /// Reads the checkout's inbox in runtime order. Contacts no model.
    public func inbox() async throws -> [InboxItem] {
        try await read(["inbox"], as: InboxView.self).items
    }
}
