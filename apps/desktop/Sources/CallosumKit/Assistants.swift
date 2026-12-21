import Foundation

/// A persistent assistant: a named identity in the data directory. It owns
/// no run and starts none; see spec 0021.
public struct Assistant: Sendable, Equatable, Decodable, Identifiable {
    public let id: String
    public let name: String
    public let created: Date
    /// The look the runtime chose or derived for it; nil from an older command.
    public let avatar: AssistantAvatar?

    public init(id: String, name: String, created: Date, avatar: AssistantAvatar? = nil) {
        self.id = id
        self.name = name
        self.created = created
        self.avatar = avatar
    }
}

/// A bot-mascot look. `chosen` is false for the runtime's default.
public struct AssistantAvatar: Sendable, Equatable, Hashable, Decodable {
    public var shape: String
    public var material: String
    public var color: String
    public var chosen: Bool

    public init(shape: String, material: String, color: String, chosen: Bool = true) {
        self.shape = shape
        self.material = material
        self.color = color
        self.chosen = chosen
    }

    /// The shapes and materials `callosum assistant avatar` accepts.
    public static let shapes = ["chat", "controller", "barbell", "lightbulb", "mug", "sprout", "watering-can"]
    public static let materials = ["flat", "fluffy", "glass", "matte", "metal", "soft"]
}

/// A memory entry the user gave the assistant. A forgotten entry is a
/// tombstone: its text is gone.
public struct AssistantMemory: Sendable, Equatable, Decodable, Identifiable {
    public let id: String
    public let text: String
    public let created: Date
    public let forgotten: Date?

    public var isForgotten: Bool { forgotten != nil }
}

/// One trigger of a responsibility and the run it started.
public struct AssistantWork: Sendable, Equatable, Decodable, Identifiable {
    public let id: String
    public let triggered: Date
    /// Empty while no run was accepted for the trigger.
    public let runID: String
    public let conversationID: String
    /// A run outcome, a recovery disposition, `unfinished` or `not_accepted`.
    public let outcome: String
    /// Whether an unfinished run's process still works on it.
    public let live: Bool

    public var acceptedRun: String? { runID.isEmpty ? nil : runID }

    private enum CodingKeys: String, CodingKey {
        case id, triggered, outcome, live
        case runID = "run_id"
        case conversationID = "conversation_id"
    }
}

/// An objective of an assistant in one workspace.
public struct Responsibility: Sendable, Equatable, Decodable, Identifiable {
    public let id: String
    /// The directory it was assigned in. It can be triggered only from there.
    public let workspace: String
    public let objective: String
    public let created: Date
    /// When it was ended; nil while active. An ended one admits no new work.
    public let ended: Date?
    public let memory: [AssistantMemory]
    public let work: [AssistantWork]

    public var isActive: Bool { ended == nil }
}

/// Everything recorded about one assistant. Responsibilities of every
/// workspace are listed.
public struct AssistantDetail: Sendable, Equatable, Decodable {
    public let assistant: Assistant
    /// Memory scoped to the assistant itself.
    public let memory: [AssistantMemory]
    public let responsibilities: [Responsibility]
    /// The projects it can start work in from its main chat (spec 0059).
    public let projects: [AssistantProject]

    public init(assistant: Assistant, memory: [AssistantMemory], responsibilities: [Responsibility], projects: [AssistantProject] = []) {
        self.assistant = assistant
        self.memory = memory
        self.responsibilities = responsibilities
        self.projects = projects
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        assistant = try c.decode(Assistant.self, forKey: .assistant)
        memory = try c.decode([AssistantMemory].self, forKey: .memory)
        responsibilities = try c.decode([Responsibility].self, forKey: .responsibilities)
        projects = try c.decodeIfPresent([AssistantProject].self, forKey: .projects) ?? []
    }

    private enum CodingKeys: String, CodingKey { case assistant, memory, responsibilities, projects }
}

/// A project an assistant is assigned to, with the checkout that hosts its work.
public struct AssistantProject: Sendable, Equatable, Decodable, Identifiable {
    public let id: String
    public let name: String
    public let workspace: String

    public init(id: String, name: String, workspace: String) {
        self.id = id
        self.name = name
        self.workspace = workspace
    }
}

/// A project of the data directory, as `callosum read projects` prints it.
public struct ProjectSummary: Sendable, Equatable, Decodable, Identifiable {
    public let id: String
    public let name: String
}

struct ProjectsView: Decodable { let projects: [ProjectSummary] }

struct AssistantsView: Decodable { let assistants: [Assistant] }

extension Callosum {
    /// The assistants of the data directory, by name. Contacts no model.
    public func assistants() async throws -> [Assistant] {
        try await read(["assistants"], as: AssistantsView.self).assistants
    }

    public func assistant(named name: String) async throws -> AssistantDetail {
        try Self.require(name, "assistant name")
        return try await read(["assistant", name], as: AssistantDetail.self)
    }

    /// Runs `callosum assistant create NAME`. Nothing else is recorded and no
    /// run starts.
    public func createAssistant(named name: String) async throws {
        try Self.require(name, "assistant name")
        // `--` first: the command's flag parser stops at the first positional.
        try await perform(["assistant", "create", "--", name])
    }

    /// Removes the named assistant. The command decides whether removal is allowed.
    public func removeAssistant(named name: String) async throws {
        try Self.require(name, "assistant name")
        try await perform(["assistant", "remove", "--", name])
    }

    /// Saves the assistant's look by stable ID. Starts no work.
    public func setAvatar(_ avatar: AssistantAvatar, for assistantID: String) async throws {
        try Self.require(assistantID, "assistant ID")
        try await perform(["assistant", "avatar", "--", assistantID, avatar.shape, avatar.material, avatar.color])
    }

    /// Records a user-provided assistant memory without starting a run.
    public func remember(assistant: String, text: String) async throws {
        try Self.require(assistant, "assistant name")
        try Self.require(text, "memory text")
        try await perform(["assistant", "remember", "--", assistant, text])
    }

    /// Runs `callosum assistant assign NAME "objective"`: records a
    /// responsibility in this checkout. It starts no run.
    public func assign(to name: String, objective: String) async throws {
        try Self.require(name, "assistant name")
        try Self.require(objective, "objective")
        try await perform(["assistant", "assign", "--", name, objective])
    }

    /// Starts `callosum assistant trigger RESPONSIBILITY_ID` as an agent run
    /// in this checkout, with the events of a follow-up. The command refuses
    /// an ended responsibility or one assigned in another directory before
    /// recording anything. Call `stop()` to interrupt it.
    public func trigger(_ responsibility: String) throws -> FollowUp {
        try Self.require(responsibility, "responsibility ID")
        return try ProcessRunner.stream(executable, arguments: ["assistant", "trigger", responsibility], in: checkout) { FollowUpEvent($0) }
    }

    /// The projects of the data directory. Contacts no model.
    public func projects() async throws -> [ProjectSummary] {
        try await read(["projects"], as: ProjectsView.self).projects
    }

    /// Assigns the named assistant to a project, or removes the assignment.
    /// It starts no work; removing keeps the project's conversations.
    public func setProject(_ project: String, assigned: Bool, for assistant: String) async throws {
        try Self.require(assistant, "assistant name")
        try Self.require(project, "project name")
        // `--` first: the flag parser stops at the first positional.
        try await perform(["project", "agent", "--", assigned ? "add" : "remove", assistant, project])
    }

    private func perform(_ arguments: [String]) async throws {
        let output = try await ProcessRunner.run(executable, arguments: arguments, in: checkout, timeout: timeout)
        guard output.status == 0 else {
            throw CommandError.failed(status: output.status, stderr: String(output.stderrText.prefix(16 << 10)))
        }
    }
}
