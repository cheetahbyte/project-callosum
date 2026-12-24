import CallosumKit
import Foundation
import Testing

@Suite struct ProviderUsageTests {
    private static let window = #"{"api":"codex","name":"primary","usedPercent":0,"windowMinutes":300,"observedAt":1797850000,"resetsAt":1797853600}"#

    @Test(arguments: [false, true]) func readsTheSelectedRoute(hosted: Bool) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let result = #"{"version":1,"windows":[\#(Self.window)]}"#
        let executable = try fixture.script("callosum", """
            echo invoked >> invocations
            cat > request.json
            echo '\(Self.reply(result, hosted: hosted))'
            """)
        let windows = try await ProviderUsage.load(executable: executable, checkout: fixture.checkout, hosted: hosted)
        #expect(try fixture.arguments(of: "callosum") == (hosted ? ["host", "bridge"] : ["usage", "--json"]))
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        let request = try Data(contentsOf: fixture.checkout.appendingPathComponent("request.json"))
        if hosted {
            #expect(try JSONSerialization.jsonObject(with: request) as? [String: AnyHashable] == ["version": 1, "op": "usage"])
        } else {
            #expect(request.isEmpty)
        }
        let window = try #require(windows.first)
        #expect(windows.count == 1)
        #expect(window.api == "codex" && window.name == "primary" && window.usedPercent == 0)
        #expect(window.windowMinutes == 300 && window.observedAt == 1797850000 && window.resetsAt == 1797853600)
    }

    @Test(arguments: [false, true]) func distinguishesEmptyFromFailureWithoutRetry(hosted: Bool) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let empty = Self.reply(#"{"version":1,"windows":[]}"#, hosted: hosted)
        let executable = try fixture.script("callosum", "echo '\(empty)'")
        #expect(try await ProviderUsage.load(executable: executable, checkout: fixture.checkout, hosted: hosted).isEmpty)

        let failed = Self.reply(#"{"version":1,"windows":[],"error":"fixture diagnostic"}"#, hosted: hosted)
        _ = try fixture.script("callosum", "echo invoked >> invocations; echo '\(failed)'")
        await #expect(throws: ProviderUsage.LoadError.unavailable) {
            try await ProviderUsage.load(executable: executable, checkout: fixture.checkout, hosted: hosted)
        }
        #expect(try String(contentsOf: fixture.checkout.appendingPathComponent("invocations"), encoding: .utf8) == "invoked\n")
    }

    @Test(arguments: [
        #"{"version":2,"windows":[]}"#, #"{"version":1}"#, #"{"version":1,"windows":null}"#,
        #"{"version":1,"windows":[],"error":null}"#,
        #"{"version":1,"windows":[{"api":"new-api","name":"primary","windowMinutes":300,"observedAt":1797850000,"resetsAt":1797853600}]}"#,
        #"{"version":1,"windows":[\#(window),\#(window)]}"#,
        #"{"version":1,"windows":[\#(window.replacingOccurrences(of: "\"usedPercent\":0", with: "\"usedPercent\":100.1"))]}"#,
        #"{"version":1,"windows":[\#(window.replacingOccurrences(of: "300", with: "0"))]}"#,
        #"{"version":1,"windows":[\#(window.replacingOccurrences(of: "1797850000", with: "1797850000.5"))]}"#,
    ]) func rejectsMalformedResult(_ result: String) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let executable = try fixture.script("callosum", "echo '\(result)'")
        await #expect(throws: ProviderUsage.LoadError.invalidReply) {
            try await ProviderUsage.load(executable: executable, checkout: fixture.checkout, hosted: false)
        }
    }

    @Test(arguments: [
        #"echo '{"version":2,"usage":{"version":1,"windows":[]}}'"#,
        #"echo '{"version":1,"error":{"code":"unavailable","message":"fixture diagnostic"}}'; exit 1"#,
        #"echo 'fixture diagnostic' >&2; exit 1"#,
    ]) func rejectsBridgeFailuresWithoutSwitchingRoutes(_ script: String) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let executable = try fixture.script("callosum", "echo invoked >> invocations; \(script)")
        await #expect(throws: (any Error).self) {
            try await ProviderUsage.load(executable: executable, checkout: fixture.checkout, hosted: true)
        }
        #expect(try fixture.arguments(of: "callosum") == ["host", "bridge"])
        #expect(try String(contentsOf: fixture.checkout.appendingPathComponent("invocations"), encoding: .utf8) == "invoked\n")
    }

    @Test(arguments: [false, true]) func rejectsOversizeOutputEvenWithAValidPrefix(hosted: Bool) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let result = Self.reply(#"{"version":1,"windows":[]}"#, hosted: hosted)
        let executable = try fixture.script("callosum", "echo '\(result)'; /usr/bin/yes ' ' | /usr/bin/head -c 17000000")
        await #expect(throws: (any Error).self) {
            try await ProviderUsage.load(executable: executable, checkout: fixture.checkout, hosted: hosted)
        }
    }

    @Test(arguments: [false, true]) func cancelsRunningHelper(hosted: Bool) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let executable = try fixture.script("callosum", "touch started; exec /bin/sleep 30")
        let read = Task { try await ProviderUsage.load(executable: executable, checkout: fixture.checkout, hosted: hosted) }
        defer { read.cancel() }
        let started = fixture.checkout.appendingPathComponent("started").path
        let deadline = ContinuousClock.now + .seconds(3)
        while !FileManager.default.fileExists(atPath: started), ContinuousClock.now < deadline {
            try await Task.sleep(for: .milliseconds(5))
        }
        try #require(FileManager.default.fileExists(atPath: started))
        read.cancel()
        await #expect(throws: CancellationError.self) { try await read.value }
    }

    private static func reply(_ result: String, hosted: Bool) -> String {
        hosted ? #"{"version":1,"usage":\#(result)}"# : result
    }
}
