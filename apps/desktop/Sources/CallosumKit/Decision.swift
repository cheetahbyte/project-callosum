import Foundation

/// The four fields of a saved assistant decision, not an instruction to act.
public struct DecisionBrief: Sendable, Equatable {
    public let finding: String
    public let evidence: String
    public let recommendation: String
    public let alternative: String
}

private struct DecisionView: Decodable {
    let runID: String
    let conversationID: String
    let available: Bool
    let finding: String
    let evidence: String
    let recommendation: String
    let alternative: String

    private enum CodingKeys: String, CodingKey {
        case runID = "run_id"
        case conversationID = "conversation_id"
        case available, finding, evidence, recommendation, alternative
    }
}

extension Callosum {
    /// Reads the decision for the exact saved work linked from the inbox.
    /// Returns nil for a valid unavailable response. Contacts no model.
    public func decision(runID: String, conversationID: String) async throws -> DecisionBrief? {
        try Self.require(runID, "run ID")
        try Self.require(conversationID, "conversation ID")
        let saved = try await read(["decision", runID], as: DecisionView.self)
        guard saved.runID == runID, saved.conversationID == conversationID else {
            throw ReadError.decisionMismatch
        }
        guard saved.available else { return nil }
        guard [saved.finding, saved.evidence, saved.recommendation, saved.alternative].allSatisfy({
            !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        }) else { throw ReadError.malformedJSON }
        return DecisionBrief(finding: saved.finding, evidence: saved.evidence,
                             recommendation: saved.recommendation, alternative: saved.alternative)
    }
}
