import CallosumKit
import Testing

@Suite struct ReadinessTests {
    @Test func readsProviderSetupInTheSelectedCheckout() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["readiness"], json: #"""
            {"version":1,"configured":false,"missing":["SOMA_URL","SOMA_TOKEN","SOMA_UPSTREAM","SOMA_MODEL"],"model":"","upstream":""}
            """#)
        let readiness = try await Callosum(executable: tool, checkout: fixture.checkout).readiness()
        #expect(try fixture.arguments(of: "callosum") == ["read", "readiness"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        #expect(!readiness.configured)
        #expect(readiness.missing == [.url, .token, .upstream, .model])
        #expect(readiness.model.isEmpty)
        #expect(readiness.upstream.isEmpty)
    }

    @Test func readsConfiguredProviderWithoutEndpointOrCredentialFields() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["readiness"], json: #"""
            {"version":1,"configured":true,"missing":[],"model":"test-model","upstream":"test-upstream"}
            """#)
        let readiness = try await Callosum(executable: tool, checkout: fixture.checkout).readiness()
        #expect(readiness.configured)
        #expect(readiness.missing.isEmpty)
        #expect(readiness.model == "test-model")
        #expect(readiness.upstream == "test-upstream")
    }

    @Test(arguments: [
        (#"{"version":2}"#, ReadError.unsupportedVersion(2)),
        ("not JSON", ReadError.malformedJSON),
        (#"{"version":1,"configured":true,"missing":null,"model":"","upstream":""}"#, .malformedJSON),
        (#"{"version":1,"configured":false,"missing":["unexpected value"],"model":"","upstream":""}"#, .malformedJSON),
    ])
    func rejectsUnexpectedReadinessOutput(json: String, error: ReadError) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["readiness"], json: json)
        await #expect(throws: error) {
            try await Callosum(executable: tool, checkout: fixture.checkout).readiness()
        }
    }

    @Test func doesNotPropagateReadinessDiagnostics() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", """
            printf '%s\\n' 'synthetic private diagnostic' >&2
            exit 1
            """)
        await #expect(throws: CommandError.failed(status: 1, stderr: "")) {
            try await Callosum(executable: tool, checkout: fixture.checkout).readiness()
        }
    }
}
