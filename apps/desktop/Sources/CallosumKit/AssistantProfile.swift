import Foundation

/// Saved assistant instructions and the selected and available user skill names.
public struct AssistantProfile: Sendable, Equatable, Decodable {
    public let instructions: String
    public let skills: [String]
    public let available: [String]
    /// Identifies the loaded state; a save based on an older one is refused.
    public let revision: String
}

extension AssistantProfile {
    /// The profile a successful command printed.
    init(output: ProcessOutput) throws {
        guard !output.stdoutTruncated else { throw ProfileResponseError.tooLarge }
        guard let profile = try? JSONDecoder().decode(Self.self, from: output.stdout) else {
            throw ProfileResponseError.invalidJSON
        }
        self = profile
    }
}

extension Callosum {
    /// Reads a profile by stable assistant ID without starting any work.
    public func assistantProfile(id: String) async throws -> AssistantProfile {
        try await profileCommand(id: id)
    }

    /// Replaces both fields, unless the profile changed since `revision`, and returns the saved profile and current skill catalog.
    public func setAssistantProfile(id: String, instructions: String, skills: [String], revision: String) async throws -> AssistantProfile {
        struct Replacement: Encodable {
            let instructions: String
            let skills: [String]
            let revision: String
        }
        let input = try JSONEncoder().encode(Replacement(instructions: instructions, skills: skills, revision: revision))
        return try await profileCommand(id: id, input: input)
    }

    private func profileCommand(id: String, input: Data? = nil) async throws -> AssistantProfile {
        try Self.require(id, "assistant ID")
        var arguments = ["assistant", "profile", id]
        if input != nil { arguments.append("--set") }
        let output = try await ProcessRunner.run(executable, arguments: arguments, in: checkout, input: input, timeout: timeout)
        guard output.status == 0 else {
            throw CommandError.failed(status: output.status, stderr: String(output.stderrText.prefix(16 << 10)))
        }
        return try AssistantProfile(output: output)
    }
}

private enum ProfileResponseError: LocalizedError {
    case tooLarge, invalidJSON

    var errorDescription: String? {
        switch self {
        case .tooLarge: "The assistant profile response was too large to load."
        case .invalidJSON: "callosum assistant profile did not return valid profile JSON."
        }
    }
}
