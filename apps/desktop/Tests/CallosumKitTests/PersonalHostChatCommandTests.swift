import CallosumKit
import Foundation
import Testing

@Suite struct PersonalHostChatCommandTests {
    private static let credential = Data(#"{"token":"secret-token","address":"box.example:8443"}"#.utf8)
    private static let prefix = ["host", "assistant", "--credential-file", "-"]

    @Test func chatNamesItsModelAndSkillBeforeTheAssistant() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let host = PersonalHostCommand(executable: try f.script("callosum", "/bin/cat > '\(f.root.path)/stdin'"), credential: Self.credential)
        let file = f.root.appendingPathComponent("a.txt")
        for await _ in try host.chat(assistantID: "a-1", message: "-Hi", requestID: "req-1",
                                     choice: .init(upstream: " up ", model: "m 1", effort: .high), skill: "review",
                                     attachments: [file]).events {}
        #expect(try f.arguments(of: "callosum") == Self.prefix + [
            "chat", "--request-id", "req-1", "--upstream", "up", "--model", "m 1", "--effort", "high",
            "--skill", "review", "--attach", file.path, "a-1", "-Hi",
        ])
        #expect(try Data(contentsOf: f.root.appendingPathComponent("stdin")) == Self.credential)
    }

    @Test func skillsAndProjectTurnsAreReadFromTheHost() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum", """
            /bin/cat > '\(f.root.path)/stdin'
            case "$5" in
            skills) echo '{"version":1,"skills":[{"name":"review","source":"user","description":"Review"}]}' ;;
            project-turns) echo '{"version":1,"id":"c","turns":[{"run_id":"r-2","prompt":"Do","steering":[],"outcome":"completed","answer":"Done"}]}' ;;
            *) exit 8 ;;
            esac
            """)
        let host = PersonalHostCommand(executable: tool, credential: Self.credential)
        #expect(try await host.skills().map(\.name) == ["review"])
        #expect(try f.arguments(of: "callosum") == Self.prefix + ["skills"])
        #expect(try await host.projectTurns(assistantID: "a-1", runID: "r-2").map(\.answer) == ["Done"])
        #expect(try f.arguments(of: "callosum") == Self.prefix + ["project-turns", "a-1", "r-2"])
        #expect(try Data(contentsOf: f.root.appendingPathComponent("stdin")) == Self.credential)
    }

    @Test func anOldHostsRefusalIsAnError() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum", "/bin/cat > /dev/null; echo 'callosum: too old' >&2; exit 1")
        let host = PersonalHostCommand(executable: tool, credential: Self.credential)
        let refusal = CommandError.failed(status: 1, stderr: "callosum: too old\n")
        await #expect(throws: refusal) { try await host.skills() }
        await #expect(throws: refusal) { try await host.projectTurns(assistantID: "a-1", runID: "r-2") }
    }
}
