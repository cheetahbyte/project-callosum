import Foundation

/// Managing the assistants of a personal host through
/// `callosum host assistant manage`. Each request goes to that host only, and
/// travels with the credential on stdin, never in arguments. IDs belong to the
/// host; paths it reports are its own.
extension PersonalHostCommand {
    public func assistantDetail(id: String) async throws -> AssistantDetail {
        try Callosum.require(id, "assistant ID")
        let detail = try ReadJSON.decode(AssistantDetail.self, from: await manage("detail", ["id": json(id)]))
        guard detail.assistant.id == id else {
            throw CommandError.invalidRequest("The host answered for another assistant. Refresh and try again.")
        }
        return detail
    }

    /// Creates an assistant on the host. Starts no run.
    public func createAssistant(named name: String) async throws {
        try Callosum.require(name, "assistant name")
        _ = try await manage("create", ["name": json(name)])
    }

    /// Archives an assistant. The host decides whether removal is allowed.
    public func removeAssistant(id: String) async throws {
        try Callosum.require(id, "assistant ID")
        _ = try await manage("remove", ["id": json(id)])
    }

    /// Appends to the assistant’s MEMORY.md on the host.
    public func remember(assistantID: String, text: String) async throws {
        try Callosum.require(assistantID, "assistant ID")
        try Callosum.require(text, "memory text")
        _ = try await manage("remember", ["id": json(assistantID), "text": json(text)])
    }

    /// Saves the assistant's look on the host. Starts no work.
    public func setAvatar(_ avatar: AssistantAvatar, for assistantID: String) async throws {
        try Callosum.require(assistantID, "assistant ID")
        let look = avatar.shape == "custom"
            ? Data(try avatar.proposalJSON().utf8)
            : try json(["shape": avatar.shape, "material": avatar.material, "color": avatar.color])
        _ = try await manage("avatar", ["id": json(assistantID), "avatar": look])
    }

    public func assistantProfile(id: String) async throws -> AssistantProfile {
        try Callosum.require(id, "assistant ID")
        return try AssistantProfile(output: await manage("profile", ["id": json(id)]))
    }

    /// Replaces both fields, unless the profile changed on the host since `revision`.
    public func setAssistantProfile(id: String, instructions: String, skills: [String], revision: String) async throws -> AssistantProfile {
        try Callosum.require(id, "assistant ID")
        return try AssistantProfile(output: await manage("set-profile", [
            "id": json(id), "instructions": json(instructions), "skills": json(skills), "revision": json(revision),
        ]))
    }

    /// The projects of the host's data directory.
    public func projects() async throws -> [ProjectSummary] {
        try ReadJSON.decode(ProjectsView.self, from: await manage("projects")).projects
    }

    /// Assigns the assistant to a project of the host, or removes the assignment. Starts no work.
    public func setProject(id project: String, assigned: Bool, for assistantID: String) async throws {
        try Callosum.require(assistantID, "assistant ID")
        try Callosum.require(project, "project ID")
        _ = try await manage(assigned ? "add-project" : "remove-project", ["id": json(assistantID), "project_id": json(project)])
    }

    /// Records a responsibility in the host's own workspace. Starts no run.
    public func assign(to assistantID: String, objective: String) async throws {
        try Callosum.require(assistantID, "assistant ID")
        try Callosum.require(objective, "objective")
        _ = try await manage("assign", ["id": json(assistantID), "objective": json(objective)])
    }

    public func endResponsibility(_ responsibility: String, of assistantID: String) async throws {
        try Callosum.require(assistantID, "assistant ID")
        try Callosum.require(responsibility, "responsibility ID")
        _ = try await manage("end", ["id": json(assistantID), "responsibility_id": json(responsibility)])
    }

    /// The largest definition file sent to a host.
    private static let largestDefinition = 64 << 10

    /// Reads or changes the host's MCP servers. Only `test` starts one, on the host.
    /// A definition is sent by content: its path means nothing there.
    package func integration(_ action: IntegrationAction) async throws -> IntegrationsView {
        let output = switch action {
        case .list: try await manage("integrations")
        case .add(let file): try await manage("add-integration", ["definition": Self.definition(in: file)])
        // The server may take the runtime's maximum of 60 seconds to start.
        case .test(let server): try await manage("test-integration", ["server": json(server)], atLeast: .seconds(90))
        case .remove(let server): try await manage("remove-integration", ["server": json(server)])
        case .assign(let server, let id): try await manage("assign-integration", ["id": json(id), "server": json(server)])
        case .unassign(let server, let id): try await manage("unassign-integration", ["id": json(id), "server": json(server)])
        }
        return try ReadJSON.decode(IntegrationsView.self, from: output)
    }

    private static func definition(in file: URL) throws -> Data {
        let handle = try FileHandle(forReadingFrom: file)
        defer { try? handle.close() }
        let data = try handle.read(upToCount: largestDefinition + 1) ?? Data()
        guard data.count <= largestDefinition, isObject(data) else {
            throw CommandError.invalidRequest("Choose a file with one JSON definition of at most 64 KB. Nothing was sent.")
        }
        return data
    }

    private static func isObject(_ data: Data) -> Bool {
        (try? JSONSerialization.jsonObject(with: data)) is [String: Any]
    }

    private func json(_ value: some Encodable) throws -> Data { try JSONEncoder().encode(value) }

    private func manage(_ action: String, _ fields: [String: Data] = [:], atLeast minimum: Duration = .zero) async throws -> ProcessOutput {
        guard Self.isObject(credential) else {
            throw CommandError.invalidRequest("The saved credential of this host can’t be used. Remove the host and pair it again.")
        }
        var request = fields
        request["action"] = try json(action)
        // The credential is passed on as the host issued it.
        let input = try object(["credential": credential, "request": object(request)])
        let output = try await ProcessRunner.run(
            executable, arguments: ["host", "assistant", "--credential-file", "-", "manage"],
            in: FileManager.default.homeDirectoryForCurrentUser, input: input, timeout: max(timeout, minimum))
        guard output.status == 0 else {
            throw CommandError.failed(status: output.status, stderr: String(output.stderrText.prefix(16 << 10)))
        }
        return output
    }

    /// A JSON object of members that are already JSON.
    private func object(_ members: [String: Data]) throws -> Data {
        var data = Data("{".utf8)
        for (index, member) in members.sorted(by: { $0.key < $1.key }).enumerated() {
            if index > 0 { data.append(Data(",".utf8)) }
            data.append(try json(member.key) + Data(":".utf8) + member.value)
        }
        return data + Data("}".utf8)
    }
}
