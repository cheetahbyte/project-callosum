import CallosumKit
import Foundation
import Testing

@Suite struct WorkspaceTests {
    @Test func createsASecondCheckoutFromTheSelectedOne() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", """
            [ $# -eq 2 ] && [ "$1" = workspace ] && [ "$2" = create ] || { echo 'unexpected invocation' >&2; exit 2; }
            printf '%s\\n' '{"version":1,"path":"/tmp/data/workspaces/abc","base":"0123456789abcdef0123456789abcdef01234567","source":"/tmp/project","extra":1}'
            """)
        let created = try await Callosum(executable: tool, checkout: fixture.checkout).createWorkspace()

        #expect(try fixture.arguments(of: "callosum") == ["workspace", "create"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        #expect(created == CreatedWorkspace(path: "/tmp/data/workspaces/abc", base: "0123456789abcdef0123456789abcdef01234567", source: "/tmp/project"))
    }

    @Test func refusalSurfacesTheCommandMessage() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", """
            echo 'callosum: /tmp/project is not in a Git repository' >&2
            exit 1
            """)
        await #expect(throws: CommandError.failed(status: 1, stderr: "callosum: /tmp/project is not in a Git repository\n")) {
            _ = try await Callosum(executable: tool, checkout: fixture.checkout).createWorkspace()
        }
    }

    @Test(arguments: [
        (#"{"version":2,"path":"/x"}"#, ReadError.unsupportedVersion(2)),
        ("not JSON", ReadError.malformedJSON),
        (#"{"version":1,"path":"/x"}"#, ReadError.malformedJSON),
    ])
    func unusableOutputIsADistinctError(output: String, expected: ReadError) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", "printf '%s\\n' '\(output)'")
        await #expect(throws: expected) {
            _ = try await Callosum(executable: tool, checkout: fixture.checkout).createWorkspace()
        }
    }
}
