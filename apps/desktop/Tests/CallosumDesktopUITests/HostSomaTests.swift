import CallosumKit
@testable import CallosumDesktopUI
import Foundation
import Testing

@Suite(.timeLimit(.minutes(1))) @MainActor struct HostSomaTests {
    @Test func showsTheCodeAndFollowsTheApproval() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.soma.reload().value
        #expect(h.soma.summary == "Not connected")
        h.soma.endpoint = " https://soma.example "
        await h.soma.connect()
        #expect(try h.calls().last == "connect https://soma.example")
        #expect(h.soma.openSignIn?.userCode == "BCDF-2345")
        #expect(!h.soma.canChooseModel)

        try h.answer(#""source":"connection","state":"ready","endpoint":"https://soma.example","user":"ada","# + h.signIn("connected"))
        await until { h.soma.openSignIn == nil }
        #expect(h.soma.summary == "Connected as ada")
        #expect(h.soma.outcome == nil)
        #expect(h.soma.canChooseModel)
        await h.soma.choose(TurnModelChoice(upstream: "u", model: "m"))
        #expect(try h.calls().last == "use u m")

        let settled = try h.calls().count
        try await Task.sleep(for: .milliseconds(150))
        #expect(try h.calls().count == settled, "nothing is polled without an open sign-in")
    }

    @Test func browserSignInUsesOnlyTheEnteredBaseAndTheRuntimeCode() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        try h.answer(#""source":"none","state":"missing","endpoint":"https://peer.example""#)
        await h.soma.reload().value
        #expect(try h.calls() == ["status"])
        try h.pending(base: "https://soma.example/team", extra: #""verification_url":"https://soma.example/peer-page","verification_url_complete":"https://soma.example/peer-page?user_code=BCDF-2345""#)

        await h.soma.connectInBrowser(base: "https://soma.example/team/", account: "ada")
        #expect(try h.calls().contains("connect https://soma.example/team"))
        #expect(h.soma.approvalPage()?.absoluteString == "https://soma.example/team/oauth/device?user_code=BCDF-2345")
        #expect(h.soma.browserAccount == "ada")
    }

    @Test(arguments: ["http://localhost", "https://user:pass@soma.example", "https://soma.example?next=x",
                      "https://soma.example#other", "https://soma.example/a/../b", "https://soma.example/%2e%2e"])
    func browserSignInRejectsUnsafeBasesBeforeContactingHost(base: String) async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.soma.reload().value
        await h.soma.connectInBrowser(base: base, account: "ada")
        #expect(try h.calls() == ["status"])
        #expect(h.soma.failure != nil)
    }

    @Test(arguments: ["invalid-code", "other-server", "delegated", "expired"])
    func browserSignInDoesNotOpenUnsafePendingGrants(kind: String) async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.soma.reload().value
        let base = kind == "other-server" ? "https://peer.example" : "https://soma.example"
        let extra = kind == "delegated" ? #", "mode":"delegated""# : ""
        try h.pending(base: base, code: kind == "invalid-code" ? "ABCD&next=x" : "BCDF-2345",
                      lifetime: kind == "expired" ? -60 : 600,
                      extra: #""verification_url":"\#(base)/peer-page"\#(extra)"#)
        await h.soma.connectInBrowser(base: "https://soma.example", account: "ada")
        #expect(h.soma.openSignIn != nil)
        #expect(h.soma.approvalPage() == nil)
    }

    @Test func aRestoredSignInCannotFallThroughToAPeerLinkWithoutLocalIntent() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        try h.answer(#""source":"none","state":"missing",\#(h.signIn("pending", more: #","user_code":"BCDF-2345","verification_url":"https://soma.example/peer-page""#))"#)
        await h.soma.reload().value
        #expect(h.soma.openSignIn != nil)
        #expect(h.soma.approvalPage(requireLocalIntent: true) == nil)
        #expect(h.soma.approvalPage() != nil, "existing approval behavior on supported builds is unchanged")
        try h.answer(#""source":"none","state":"missing""#)
        await h.soma.reload().value
        await h.soma.connect()
        #expect(h.soma.approvalPage(requireLocalIntent: true)?.absoluteString == "https://soma.example/oauth/device")
    }

    @Test func browserSignInDoesNotFollowAReplacementAttempt() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.soma.reload().value
        try h.pending()
        await h.soma.connectInBrowser(base: "https://soma.example", account: "ada")
        #expect(h.soma.approvalPage() != nil)
        try h.answer(#""source":"none","state":"missing","sign_in":{"id":"replacement","state":"pending","endpoint":"https://soma.example","user_code":"BCDF-2345","expires_at":"\#(Date().addingTimeInterval(600).ISO8601Format())","verification_url":"https://soma.example/peer-page"}"#)
        await h.soma.reload().value
        #expect(h.soma.openSignIn?.id == "replacement")
        #expect(h.soma.approvalPage() == nil)
    }

    @Test func cancelsTheSignInItShows() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.soma.connect()
        try h.answer(#""source":"none","state":"missing","# + h.signIn("cancelled"))
        await h.soma.cancel()
        #expect(try h.calls().contains("cancel s-1"))
        #expect(h.soma.openSignIn == nil)
        #expect(h.soma.outcome == "Sign-in cancelled.")
    }

    @Test(arguments: [("expired", "expired"), ("denied", "denied"), ("failed", "Sign-in failed")])
    func saysHowASignInEnded(state: String, words: String) async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.soma.connect()
        try h.answer(#""source":"none","state":"missing","# + h.signIn(state))
        await until { h.soma.openSignIn == nil }
        #expect(h.soma.outcome?.contains(words) == true)
    }

    @Test func aHostThatRestartedDuringTheSignInAsksToConnectAgain() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.soma.connect()
        try h.answer(#""source":"none","state":"missing""#)
        await until { h.soma.openSignIn == nil }
        #expect(h.soma.outcome?.contains("restarted") == true)
    }

    @Test func aRevokedConnectionAsksToReconnectAtTheSameServer() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        try h.answer(#""source":"connection","state":"rejected","endpoint":"https://soma.example","# + h.signIn("connected"))
        await h.soma.reload().value
        #expect(h.soma.summary.contains("Connect again"))
        #expect(!h.soma.canChooseModel)
        await h.soma.connect()
        #expect(try h.calls().last == "connect https://soma.example")
        #expect(h.soma.openSignIn != nil)
    }

    @Test func aLostHostKeepsTheCodeAndRecovers() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.soma.connect()
        try h.fixture.write("", to: "offline")
        await until { h.soma.failure != nil }
        #expect(h.soma.failure?.contains("cannot reach the host") == true)
        #expect(h.soma.openSignIn?.userCode == "BCDF-2345")
        try h.answer(#""source":"connection","state":"ready","user":"ada","# + h.signIn("connected"))
        try FileManager.default.removeItem(at: h.fixture.root.appendingPathComponent("offline"))
        await until { h.soma.openSignIn == nil }
        #expect(h.soma.failure == nil)
        #expect(h.soma.summary == "Connected as ada")
    }

    @Test func aRefusedServerIsReportedAndCanBeCorrected() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        h.soma.endpoint = "refused"
        await h.soma.connect()
        #expect(h.soma.failure?.contains("must be an https URL") == true)
        #expect(h.soma.endpoint == "refused")
        #expect(!h.soma.isChanging)
        #expect(h.soma.openSignIn == nil)
    }

    @Test func followsTheAccountOrAnOverrideAndDisconnects() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        try h.answer(#""source":"connection","state":"ready","endpoint":"https://soma.example","access":"inference","upstream":"u","model":"m","effort":"high","model_source":"account","effort_source":"account""#)
        await h.soma.reload().value
        #expect(h.soma.modelName == "u/m · high (Soma account default)")
        #expect(h.soma.status?.ownChoice == .init())
        #expect(h.soma.status?.accountPage?.absoluteString == "https://soma.example/dashboard/settings")
        await h.soma.choose(.init(upstream: "u", model: "n", effort: .low))
        #expect(try h.calls().last == "use --effort low u n")
        await h.soma.choose(.init())
        #expect(try h.calls().last == "use --account-default")
        try h.answer(#""source":"none","state":"missing","message":"revoke it in Soma""#)
        await h.soma.disconnect()
        #expect(try h.calls().last == "disconnect")
        #expect(h.soma.notice == "revoke it in Soma")
        #expect(h.soma.summary == "Not connected")
    }

    @Test func offersTheServerOfAnotherRuntimeWithoutConnecting() async throws {
        let name = "callosum-soma-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: name))
        defer { defaults.removePersistentDomain(forName: name) }
        let first = try Harness(suggestion: .init(defaults: defaults)), second = try Harness(suggestion: .init(defaults: defaults))
        defer { first.fixture.remove(); second.fixture.remove() }
        try first.answer(#""source":"connection","state":"ready","endpoint":"https://soma.example""#)
        await first.soma.reload().value
        await second.soma.reload().value
        #expect(second.soma.endpoint == "https://soma.example")
        #expect(try second.calls() == ["status"])
    }

    @Test func neverPassesACredentialInTheAddressToACommand() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.soma.reload().value
        h.soma.endpoint = "https://ada:secret@soma.example"
        await h.soma.connect()
        #expect(h.soma.failure?.contains("only the server’s address") == true)
        #expect(try h.calls() == ["status"])
    }

    private func until(_ condition: @MainActor () -> Bool) async {
        let deadline = ContinuousClock.now + .seconds(5)
        while !condition(), ContinuousClock.now < deadline { try? await Task.sleep(for: .milliseconds(10)) }
    }

    @MainActor private struct Harness {
        let fixture: Fixture
        let soma: HostSoma

        /// The host answers with the file `status`; connect opens a sign-in.
        init(suggestion: SomaServerSuggestion? = nil) throws {
            let f = try Fixture()
            fixture = f
            let tool = try f.script("callosum", #"""
                root='\#(f.root.path)'
                [ "$1 $2 $3 $4" = 'host soma --credential-file -' ] && [ "$(/bin/cat)" = credential ] || exit 8
                shift 4
                if [ -f "$root/offline" ]; then echo 'callosum: cannot reach the host' >&2; exit 1; fi
                echo "$*" >> "$root/calls"
                case "$*" in
                'connect refused') echo 'callosum: the Soma endpoint must be an https URL' >&2; exit 1 ;;
                connect*) /bin/cp "$root/pending" "$root/status" ;;
                esac
                /bin/cat "$root/status"
                """#)
            soma = HostSoma(retryDelay: .milliseconds(20), suggestion: suggestion) { PersonalHostCommand(executable: tool, credential: Data("credential".utf8)) }
            try answer(#""source":"none","state":"missing""#)
            try f.write(#"{"version":1,"source":"none","state":"missing",\#(signIn("pending", more: #","user_code":"BCDF-2345","verification_url":"https://soma.example/oauth/device""#))}"#, to: "pending")
        }

        func pending(base: String = "https://soma.example", code: String = "BCDF-2345", lifetime: TimeInterval = 600,
                     extra: String = #""verification_url":"https://soma.example/oauth/device""#) throws {
            let expiry = Date().addingTimeInterval(lifetime).ISO8601Format()
            try fixture.write(#"{"version":1,"source":"none","state":"missing","sign_in":{"id":"s-1","state":"pending","endpoint":"\#(base)","user_code":"\#(code)","expires_at":"\#(expiry)",\#(extra)}}"#, to: "pending")
        }

        func signIn(_ state: String, more: String = "") -> String {
            #""sign_in":{"id":"s-1","state":"\#(state)","endpoint":"https://soma.example"\#(more)}"#
        }

        func answer(_ fields: String) throws { try fixture.write(#"{"version":1,\#(fields)}"#, to: "status") }

        func calls() throws -> [String] {
            try String(contentsOf: fixture.root.appendingPathComponent("calls"), encoding: .utf8).split(separator: "\n").map(String.init)
        }
    }
}
