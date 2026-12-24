import CallosumKit
@testable import CallosumDesktopUI
import Foundation
import Testing

/// This Mac's own runtime, whose sign-in lasts as long as its command.
@Suite(.timeLimit(.minutes(1))) @MainActor struct LocalSomaTests {
    @Test func aMacUsedOnlyAsAClientHasNoError() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.soma.reload().value
        #expect(h.soma.summary == "Not connected")
        #expect(h.soma.failure == nil && h.soma.outcome == nil && h.soma.notice == nil)
    }

    @Test func connectsAfterTheApproval() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        h.soma.endpoint = "https://soma.example"
        await h.soma.connect()
        #expect(h.soma.openSignIn?.approvalPage?.absoluteString == "https://soma.example/oauth/device?user_code=BCDF-2345")
        try h.fixture.write("", to: "approved")
        await until { h.soma.openSignIn == nil }
        #expect(h.soma.summary == "Connected as ada")
        await h.soma.reload().value
        #expect(h.soma.outcome == nil)
        #expect(try h.calls().first == "connect https://soma.example")
    }

    @Test func cancellingInterruptsTheCommand() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.soma.connect()
        await h.soma.cancel()
        #expect(h.soma.openSignIn == nil)
        #expect(h.soma.outcome == "Sign-in cancelled.")
        #expect(try h.calls().contains("interrupted"))
    }

    @Test func aRefusedServerShowsTheReason() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        h.soma.endpoint = "refused"
        await h.soma.connect()
        #expect(h.soma.failure?.contains("must be an https URL") == true)
        #expect(!h.soma.isChanging && h.soma.openSignIn == nil)
    }

    @Test func quittingCancelsAnOpenSignIn() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.soma.connect()
        h.app.prepareToQuit()
        await until { (try? h.calls().contains("interrupted")) == true }
        #expect(try h.calls().contains("interrupted"))
    }

    private func until(_ condition: @MainActor () -> Bool) async {
        let deadline = ContinuousClock.now + .seconds(5)
        while !condition(), ContinuousClock.now < deadline { try? await Task.sleep(for: .milliseconds(10)) }
    }

    @MainActor private struct Harness {
        let fixture: Fixture
        let app: AppModel
        var soma: HostSoma { app.soma }
        private let suite: String

        init() throws {
            let f = try Fixture()
            fixture = f
            let tool = try f.script("callosum", #"""
                root='\#(f.root.path)'
                [ "$1 $2" = 'soma --json' ] || exit 9
                shift 2
                echo "$*" >> "$root/calls"
                signin() { printf '"sign_in":{"id":"s-1","state":"%s","endpoint":"https://soma.example"%s}' "$1" "$2"; }
                ready='"source":"connection","state":"ready","endpoint":"https://soma.example","user":"ada"'
                case "$1" in
                connect)
                    if [ "$2" = refused ]; then echo 'callosum: the Soma endpoint must be an https URL' >&2; exit 1; fi
                    trap 'echo interrupted >> "$root/calls"; echo "{\"version\":1,\"source\":\"none\",\"state\":\"missing\",$(signin cancelled)}"; exit 130' INT
                    echo "{\"version\":1,\"source\":\"none\",\"state\":\"missing\",$(signin pending ',"user_code":"BCDF-2345","verification_url":"https://soma.example/oauth/device","verification_url_complete":"https://soma.example/oauth/device?user_code=BCDF-2345"')}"
                    while [ ! -f "$root/approved" ] && [ -d "$root" ]; do /bin/sleep 0.02; done
                    echo "{\"version\":1,$ready,$(signin connected)}" ;;
                *)
                    if [ -f "$root/approved" ]; then echo "{\"version\":1,$ready}"; else echo '{"version":1,"source":"none","state":"missing"}'; fi ;;
                esac
                """#)
            suite = "callosum-local-soma-\(UUID().uuidString)"
            let defaults = UserDefaults(suiteName: suite)!
            defaults.removePersistentDomain(forName: suite)
            app = AppModel(defaults: defaults, environment: ["CALLOSUM_BIN": tool.path, "PATH": ""], hostReconnectDelay: .milliseconds(20))
        }

        func calls() throws -> [String] {
            try String(contentsOf: fixture.root.appendingPathComponent("calls"), encoding: .utf8).split(separator: "\n").map(String.init)
        }
    }
}
