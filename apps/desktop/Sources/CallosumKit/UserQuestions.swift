import Foundation

public struct UserQuestion: Decodable, Equatable, Identifiable, Sendable {
    static let interactiveEnvironment = ["CALLOSUM_ACTIVITY": "stderr", "CALLOSUM_INTERACTIVE_QUESTIONS": "1",
                                         "CALLOSUM_DESKTOP_RUNTIME": "1"]

    public struct Option: Decodable, Equatable, Identifiable, Sendable {
        public let id: String
        public let label: String
        public let preview: String?
    }

    public let id: String
    public let conversationID: String
    public let runID: String
    public let assistant: String
    public let project: String?
    public let question: String
    public let options: [Option]
    public let recommended: String?
    public let reason: String?

    private enum CodingKeys: String, CodingKey {
        case id, assistant, project, question, options, recommended, reason
        case conversationID = "conversation_id", runID = "run_id"
    }
}

public enum UserQuestionAnswer: Sendable, Encodable {
    case option(String), custom(String)

    private enum CodingKeys: String, CodingKey { case optionID = "option_id", custom }

    public func encode(to encoder: any Encoder) throws {
        var values = encoder.container(keyedBy: CodingKeys.self)
        switch self {
        case .option(let id): try values.encode(id, forKey: .optionID)
        case .custom(let text): try values.encode(text, forKey: .custom)
        }
    }
}

extension Callosum {
    public func userQuestions() async throws -> [UserQuestion] {
        let output = try await questionCommand(["list"])
        return try ReadJSON.decode(UserQuestionsView.self, from: output).questions
    }

    public func answerUserQuestion(_ question: UserQuestion, with answer: UserQuestionAnswer) async throws {
        _ = try await questionCommand(["answer", question.id], input: JSONEncoder().encode(answer))
    }

    private func questionCommand(_ args: [String], input: Data? = nil) async throws -> ProcessOutput {
        let output = try await ProcessRunner.run(executable, arguments: ["question"] + args,
                                                 in: checkout, input: input, timeout: timeout)
        guard output.status == 0 else {
            throw CommandError.failed(status: output.status, stderr: String(output.stderrText.prefix(4096)))
        }
        return output
    }
}

private struct UserQuestionsView: Decodable { let questions: [UserQuestion] }
