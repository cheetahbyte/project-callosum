import CallosumKit
import Foundation
import Testing

@Suite struct AssistantManagementOnPersonalHostTests {
    private static let credential = #"{"name":"mac","token":"secret-token","address":"box.example:8443","later":1}"#
    private static let answers = #"""
        case "$(/bin/cat "$root/stdin")" in
        *'"action":"detail"'*) echo '{"version":1,"assistant":{"id":"a-1","name":"Ada","created":"2026-12-20T10:00:00Z"},"memory":{"text":"brief","path":"/host/MEMORY.md","problem":""},"responsibilities":[],"projects":[{"id":"p-1","name":"crumble","workspace":"/host/crumble"}]}' ;;
        *'"action":"projects"'*) echo '{"version":1,"projects":[{"id":"p-1","name":"crumble"}]}' ;;
        *profile'"'*) echo '{"instructions":"saved","skills":["notes"],"available":["notes"],"revision":"r2"}' ;;
        *integration*) echo '{"version":1,"servers":[{"name":"demo","assistant_ids":["a-1"]}],"tools":["lookup"]}' ;;
        esac
        """#

    private struct Host {
        let fixture: Fixture
        let command: PersonalHostCommand

        init(_ body: String = answers) throws {
            fixture = try Fixture()
            let tool = try fixture.script("callosum", "root='\(fixture.root.path)'\n/bin/cat > \"$root/stdin\"\n\(body)")
            command = PersonalHostCommand(executable: tool, credential: Data(credential.utf8))
        }

        /// The request the host received, after checking how it and the credential travelled.
        func request() throws -> NSDictionary {
            #expect(try fixture.arguments(of: "callosum") == ["host", "assistant", "--credential-file", "-", "manage"])
            let input = try JSONSerialization.jsonObject(with: Data(contentsOf: fixture.root.appendingPathComponent("stdin")))
            let object = try #require(input as? [String: Any])
            #expect(Set(object.keys) == ["credential", "request"])
            #expect(object["credential"] as? NSDictionary == (try JSONSerialization.jsonObject(with: Data(credential.utf8)) as? NSDictionary))
            return try #require(object["request"] as? NSDictionary)
        }
    }

    @Test func readsAnAssistantByItsStableID() async throws {
        let h = try Host()
        defer { h.fixture.remove() }
        let detail = try await h.command.assistantDetail(id: "a-1")
        #expect(try h.request() == ["action": "detail", "id": "a-1"])
        #expect(detail.memory.text == "brief")
        #expect(detail.projects.map(\.id) == ["p-1"])
        await #expect(throws: CommandError.self, "another assistant's record is not this one's") {
            try await h.command.assistantDetail(id: "a-2")
        }
        #expect(try await h.command.projects().map(\.name) == ["crumble"])
        #expect(try h.request() == ["action": "projects"])
    }

    @Test func changesNameTheirTargetAndKeepTextOutOfArguments() async throws {
        let h = try Host()
        defer { h.fixture.remove() }
        try await h.command.createAssistant(named: "--Ada \"B\"")
        #expect(try h.request() == ["action": "create", "name": "--Ada \"B\""])
        try await h.command.removeAssistant(id: "a-1")
        #expect(try h.request() == ["action": "remove", "id": "a-1"])
        try await h.command.remember(assistantID: "a-1", text: "line\ntwo 🪶")
        #expect(try h.request() == ["action": "remember", "id": "a-1", "text": "line\ntwo 🪶"])
        try await h.command.setProject(id: "p-1", assigned: true, for: "a-1")
        #expect(try h.request() == ["action": "add-project", "id": "a-1", "project_id": "p-1"])
        try await h.command.setProject(id: "p-1", assigned: false, for: "a-1")
        #expect(try h.request() == ["action": "remove-project", "id": "a-1", "project_id": "p-1"])
        try await h.command.assign(to: "a-1", objective: "Check it")
        #expect(try h.request() == ["action": "assign", "id": "a-1", "objective": "Check it"])
        try await h.command.endResponsibility("r-1", of: "a-1")
        #expect(try h.request() == ["action": "end", "id": "a-1", "responsibility_id": "r-1"])
    }

    @Test func profileSavesNameTheRevisionTheyReplace() async throws {
        let h = try Host()
        defer { h.fixture.remove() }
        #expect(try await h.command.assistantProfile(id: "a-1").revision == "r2")
        #expect(try h.request() == ["action": "profile", "id": "a-1"])
        let saved = try await h.command.setAssistantProfile(id: "a-1", instructions: "new", skills: ["notes"], revision: "r1")
        #expect(try h.request() == ["action": "set-profile", "id": "a-1", "instructions": "new", "skills": ["notes"], "revision": "r1"])
        #expect(saved.instructions == "saved")
    }

    @Test func avatarsAreSentAsPresetOrGeometry() async throws {
        let h = try Host()
        defer { h.fixture.remove() }
        try await h.command.setAvatar(.init(shape: "mug", material: "soft", color: "#3b82f6"), for: "a-1")
        #expect(try h.request() == ["action": "avatar", "id": "a-1", "avatar": ["shape": "mug", "material": "soft", "color": "#3b82f6"]])
        let source = ##"{"name":"Nimbus","body":{"path":"M20 60 Q5 30 35 25 Z"},"eyes":{"x":50,"y":45,"spacing":18,"scale":1.5},"material":"fluffy","color":"#8b5cf6"}"##
        try await h.command.setAvatar(try #require(AssistantAvatar.proposal(source)), for: "a-1")
        #expect(try h.request()["avatar"] as? NSDictionary == (try JSONSerialization.jsonObject(with: Data(source.utf8)) as? NSDictionary))
    }

    @Test func integrationsAreAddedByContentNotByAPathOfThisMac() async throws {
        let h = try Host()
        defer { h.fixture.remove() }
        let file = h.fixture.root.appendingPathComponent("demo.json")
        try Data(#"{"name":"demo","command":["/bin/demo"]}"#.utf8).write(to: file)
        #expect(try await h.command.integration(.add(file)).servers.map(\.name) == ["demo"])
        #expect(try h.request() == ["action": "add-integration", "definition": ["name": "demo", "command": ["/bin/demo"]]])
        #expect(try await h.command.integration(.test("demo")).tools == ["lookup"])
        #expect(try h.request() == ["action": "test-integration", "server": "demo"])
        for (action, request) in [
            (IntegrationAction.list, ["action": "integrations"]),
            (.remove("demo"), ["action": "remove-integration", "server": "demo"]),
            (.assign("demo", assistantID: "a-1"), ["action": "assign-integration", "id": "a-1", "server": "demo"]),
            (.unassign("demo", assistantID: "a-1"), ["action": "unassign-integration", "id": "a-1", "server": "demo"]),
        ] {
            _ = try await h.command.integration(action)
            #expect(try h.request() == request as NSDictionary)
        }
    }

    @Test(arguments: [#"{"a":1},"action":{}"#, "[]", String(repeating: " ", count: 70_000) + "{}"])
    func anUnusableDefinitionIsNotSent(_ text: String) async throws {
        let h = try Host()
        defer { h.fixture.remove() }
        let file = h.fixture.root.appendingPathComponent("bad.json")
        try Data(text.utf8).write(to: file)
        await #expect(throws: CommandError.self) { try await h.command.integration(.add(file)) }
        #expect(!FileManager.default.fileExists(atPath: h.fixture.root.appendingPathComponent("stdin").path))
    }

    @Test func anOldHostsRefusalIsAnError() async throws {
        let h = try Host("echo \"callosum: the host's Callosum is too old for this; update it\" >&2; exit 1")
        defer { h.fixture.remove() }
        await #expect(throws: CommandError.failed(status: 1, stderr: "callosum: the host's Callosum is too old for this; update it\n")) {
            try await h.command.assistantDetail(id: "a-1")
        }
    }
}
