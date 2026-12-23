import CallosumKit
import Foundation
import Observation

/// The runtime that keeps the screenshots of a chat's runs. Nothing is read from another.
enum EvidenceSource {
    case local(Callosum)
    case host(PersonalHostCommand, assistantID: String)

    fileprivate func screenshots(runID: String) async throws -> [Screenshot] {
        switch self {
        case .local(let tool): try await tool.screenshots(runID: runID)
        case .host(let command, let assistant): try await command.screenshots(assistantID: assistant, runID: runID)
        }
    }

    fileprivate func image(runID: String, operationID: String) async throws -> Data {
        switch self {
        case .local(let tool): try await tool.screenshot(runID: runID, operationID: operationID)
        case .host(let command, let assistant):
            try await command.screenshot(assistantID: assistant, runID: runID, operationID: operationID)
        }
    }
}

/// The screenshots of one turn, read only when asked for and kept in memory.
@MainActor @Observable
final class TurnEvidence {
    /// The tool that takes them, as a turn's activity names it.
    nonisolated static let tool = "computer_desktop"
    /// How many images one step fetches, latest first.
    static let step = 4

    private(set) var screenshots: Loadable<[Screenshot]> = .idle
    private(set) var images: [String: Loadable<Data>] = [:]
    private(set) var shown = TurnEvidence.step

    var visible: [Screenshot] { (screenshots.value ?? []).suffix(shown) }
    var hidden: Int { max(0, (screenshots.value?.count ?? 0) - shown) }

    /// Reads what is not loaded yet, also after a failure. Cancelling leaves it unread.
    func load(runID: String, from source: EvidenceSource) async {
        if screenshots.value == nil {
            screenshots = .loading
            do {
                let list = try await source.screenshots(runID: runID)
                try Task.checkCancellation()
                screenshots = .loaded(list)
            } catch {
                screenshots = Task.isCancelled ? .idle : .failed(error.localizedDescription)
                return
            }
        }
        for item in visible.reversed() where images[item.id]?.value == nil {
            images[item.id] = .loading
            do {
                let data = try await source.image(runID: runID, operationID: item.id)
                try Task.checkCancellation()
                images[item.id] = .loaded(data)
            } catch {
                images[item.id] = Task.isCancelled ? nil : .failed(error.localizedDescription)
                if Task.isCancelled { return }
            }
        }
    }

    func showEarlier() { shown += Self.step }
}
