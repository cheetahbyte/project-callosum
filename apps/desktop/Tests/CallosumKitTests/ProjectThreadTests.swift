import CallosumKit
import Foundation
import Testing

@Suite struct ProjectThreadTests {
    @Test func readsTitledThreadsInCommandOrderWithOriginalWorkspaces() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["threads"], json: """
            {"version":1,"threads":[
                {"id":"linked-chat","workspace":"/project-linked","title":"Fix layout","state":"completed","updated":"2026-12-20T10:15:30.123456789Z"},
                {"id":"main-chat","workspace":"/project","title":"Review tests","state":"unfinished","updated":"2026-12-19T07:00:00Z"}
            ]}
            """)
        let threads = try await Callosum(executable: tool, checkout: fixture.checkout).threads()

        #expect(try fixture.arguments(of: "callosum") == ["read", "threads"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        #expect(threads.map(\.id) == ["linked-chat", "main-chat"])
        #expect(threads.map(\.workspace) == ["/project-linked", "/project"])
        #expect(threads.map(\.title) == ["Fix layout", "Review tests"])
        #expect(threads.map(\.state) == ["completed", "unfinished"])
        #expect(threads.map(\.updated) == [Date(timeIntervalSince1970: 1_797_761_730).addingTimeInterval(0.123456789),
                                           Date(timeIntervalSince1970: 1_797_663_600)])
    }

    @Test func distinguishesAnEmptyProjectFromAnUnsupportedSchema() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["threads"], json: #"{"version":1,"threads":[]}"#)
        let client = Callosum(executable: tool, checkout: fixture.checkout)
        #expect(try await client.threads().isEmpty)

        _ = try fixture.readCommand(["threads"], json: #"{"version":2,"other_payload":true}"#)
        await #expect(throws: ReadError.unsupportedVersion(2)) { _ = try await client.threads() }
    }
}
