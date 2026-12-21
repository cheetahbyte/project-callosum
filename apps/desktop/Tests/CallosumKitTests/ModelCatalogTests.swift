import CallosumKit
import Foundation
import Testing

@Suite struct ModelCatalogTests {
    @Test func localDiscoveryPreservesGroupsEffortsAndPartialFailures() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let executable = try fixture.script("callosum", """
            cat <<'JSON'
            {"version":1,"upstreams":["West","East","Empty","Down"],"models":[
                {"upstream":"West","id":"Text-1","efforts":["off","high","xhigh"]},
                {"upstream":"West","id":"Code","efforts":[]},
                {"upstream":"East","id":"Text-1","efforts":[]}],
             "failures":[{"upstream":"Down","message":"Unavailable"}]}
            JSON
            """)
        let catalog = try await ModelCatalog.load(executable: executable, checkout: fixture.checkout, hosted: false)
        #expect(try fixture.arguments(of: "callosum") == ["models", "--json"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        #expect(catalog.upstreams == ["West", "East", "Empty", "Down"])
        #expect(catalog.failures.map(\.upstream) == ["Down"])
        #expect(catalog.failures.map(\.message) == ["Unavailable"])
        #expect(catalog.models.first?.efforts == [.off, .high, .xhigh])
        #expect(catalog.models.last?.efforts == [])
        #expect(Set(catalog.models).count == 3)
        #expect(catalog.matching(" \n") == catalog.models)
        #expect(catalog.matching(" weS ").map(\.id) == ["Text-1", "Code"])
        #expect(catalog.matching("EXT-").map(\.upstream) == ["West", "East"])
        #expect(catalog.matching("absent").isEmpty)
    }

    @Test func hostedDiscoveryRequestsModelsInCheckout() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let executable = try fixture.script("callosum", """
            cat > request.json
            echo '{"version":1,"type":"models","catalog":{"version":1,"upstreams":[],"models":[],"failures":[]}}'
            """)
        let catalog = try await ModelCatalog.load(executable: executable, checkout: fixture.checkout, hosted: true)
        #expect(catalog.models.isEmpty)
        #expect(try fixture.arguments(of: "callosum") == ["host", "bridge"])
        let request = try Data(contentsOf: fixture.checkout.appendingPathComponent("request.json"))
        #expect(try JSONSerialization.jsonObject(with: request) as? [String: AnyHashable] == ["version": 1, "op": "models"])
    }

    @Test(arguments: [false, true]) func globalFailureDespiteSuccessfulExit(hosted: Bool) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let catalog = #"{"version":1,"upstreams":[],"models":[],"failures":[],"error":"Check your token."}"#
        let reply = hosted ? #"{"version":1,"type":"models","catalog":\#(catalog)}"# : catalog
        let executable = try fixture.script("callosum", "cat >/dev/null; echo '\(reply)'")
        do {
            _ = try await ModelCatalog.load(executable: executable, checkout: fixture.checkout, hosted: hosted)
            Issue.record("Expected discovery failure")
        } catch {
            #expect(error.localizedDescription == "Check your token.")
        }
    }

    @Test func hostRefusalDoesNotFallBackToLocalDiscovery() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let executable = try fixture.script("callosum", """
            cat >/dev/null
            echo '{"version":1,"error":{"code":"unavailable","message":"No host"}}'
            exit 1
            """)
        await #expect(throws: HostBridgeError.refused(code: .unavailable, message: "No host")) {
            try await ModelCatalog.load(executable: executable, checkout: fixture.checkout, hosted: true)
        }
        #expect(try fixture.arguments(of: "callosum") == ["host", "bridge"])
    }

    @Test func rejectsUnknownCatalogVersion() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let executable = try fixture.script("callosum", #"echo '{"version":2,"upstreams":[],"models":[],"failures":[]}'"#)
        await #expect(throws: (any Error).self) {
            try await ModelCatalog.load(executable: executable, checkout: fixture.checkout, hosted: false)
        }
    }
}
