import CallosumKit
import Foundation
import Testing

@Suite struct EvidenceTests {
    private static let png = Data([0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0xFF, 0x0A])
    private static let list = #"{"version":1,"run_id":"run-1","screenshots":[{"operation_id":"op-1","size":11,"captured_at":"2026-12-22T10:00:00.5Z"}]}"#

    /// Answers every read with a file, so a test decides what the command sends.
    private func tool(_ f: Fixture, reply: Data) throws -> URL {
        let file = f.root.appendingPathComponent("reply")
        try reply.write(to: file)
        return try f.script("callosum", "[ \"$1\" = read ] || /bin/cat > '\(f.root.path)/stdin'\n/bin/cat '\(file.path)'")
    }

    @Test func screenshotsAreReadFromThisMacByExactRunAndOperation() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let local = Callosum(executable: try tool(f, reply: Data(Self.list.utf8)), checkout: f.checkout)
        let found = try await local.screenshots(runID: "run-1")
        #expect(found.map(\.operationID) == ["op-1"])
        #expect(try f.arguments(of: "callosum") == ["read", "screenshots", "run-1"])
        await #expect(throws: (any Error).self, "a list of another run") { try await local.screenshots(runID: "run-2") }

        _ = try tool(f, reply: Self.png)
        #expect(try await local.screenshot(runID: "run-1", operationID: "op-1") == Self.png)
        #expect(try f.arguments(of: "callosum") == ["read", "screenshot", "run-1", "op-1"])
    }

    @Test func aHostIsAskedForTheAssistantsRunWithTheCredentialOnStdin() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let credential = Data(#"{"token":"secret-token","address":"box.example:8443"}"#.utf8)
        let host = PersonalHostCommand(executable: try tool(f, reply: Data(Self.list.utf8)), credential: credential)
        let prefix = ["host", "assistant", "--credential-file", "-"]
        #expect(try await host.screenshots(assistantID: "a-1", runID: "run-1").count == 1)
        #expect(try f.arguments(of: "callosum") == prefix + ["screenshots", "a-1", "run-1"])
        _ = try tool(f, reply: Self.png)
        #expect(try await host.screenshot(assistantID: "a-1", runID: "run-1", operationID: "op-1") == Self.png)
        #expect(try f.arguments(of: "callosum") == prefix + ["screenshot", "a-1", "run-1", "op-1"])
        #expect(try Data(contentsOf: f.root.appendingPathComponent("stdin")) == credential)
    }

    @Test(arguments: [Data("not an image".utf8), png + Data(count: 512 << 10)])
    func onlyAWholeBoundedPNGIsAScreenshot(reply: Data) async throws {
        let f = try Fixture()
        defer { f.remove() }
        let local = Callosum(executable: try tool(f, reply: reply), checkout: f.checkout)
        await #expect(throws: (any Error).self) { try await local.screenshot(runID: "run-1", operationID: "op-1") }
    }
}
