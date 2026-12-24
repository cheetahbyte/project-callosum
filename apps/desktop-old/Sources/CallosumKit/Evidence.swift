import Foundation

/// A screenshot one operation of a run took on a paired Computer.
public struct Screenshot: Sendable, Equatable, Decodable, Identifiable {
    public let operationID: String
    public let size: Int
    public let capturedAt: Date
    public var id: String { operationID }

    private enum CodingKeys: String, CodingKey {
        case operationID = "operation_id", size, capturedAt = "captured_at"
    }

    /// The largest one the runtime saves.
    static let limit = 512 << 10

    static func list(_ output: ProcessOutput, runID: String) throws -> [Screenshot] {
        let view = try ReadJSON.decode(ScreenshotsView.self, from: output)
        guard view.runID == runID else { throw CommandError.invalidRequest("Callosum sent the screenshots of another run.") }
        return view.screenshots
    }

    static func image(_ output: ProcessOutput) throws -> Data {
        guard !output.stdoutTruncated, output.stdout.starts(with: [0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A]) else {
            throw CommandError.invalidRequest("Callosum did not send a whole screenshot.")
        }
        return output.stdout
    }
}

private struct ScreenshotsView: Decodable {
    let runID: String
    let screenshots: [Screenshot]

    private enum CodingKeys: String, CodingKey { case runID = "run_id", screenshots }
}

extension Callosum {
    /// The screenshots of exactly this run of this Mac, oldest first.
    public func screenshots(runID: String) async throws -> [Screenshot] {
        try Self.require(runID, "run ID")
        return try Screenshot.list(await readOutput(["screenshots", runID]), runID: runID)
    }

    /// The PNG one operation of that run took.
    public func screenshot(runID: String, operationID: String) async throws -> Data {
        try Self.require(runID, "run ID")
        try Self.require(operationID, "operation ID")
        return try Screenshot.image(await readOutput(["screenshot", runID, operationID], limit: Screenshot.limit))
    }
}

extension PersonalHostCommand {
    /// The screenshots of a turn of the assistant's chat, or of project work it started.
    public func screenshots(assistantID: String, runID: String) async throws -> [Screenshot] {
        try Callosum.require(assistantID, "assistant ID")
        try Callosum.require(runID, "run ID")
        return try Screenshot.list(await perform(["screenshots", assistantID, runID]), runID: runID)
    }

    public func screenshot(assistantID: String, runID: String, operationID: String) async throws -> Data {
        try Callosum.require(assistantID, "assistant ID")
        try Callosum.require(runID, "run ID")
        try Callosum.require(operationID, "operation ID")
        return try Screenshot.image(await perform(["screenshot", assistantID, runID, operationID], limit: Screenshot.limit))
    }
}
