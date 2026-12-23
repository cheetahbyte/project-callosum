import CallosumKit
import Foundation
import Testing

@Suite struct PersonalHostSomaTests {
    private static let pending = """
        {"version":1,"source":"none","state":"missing","sign_in":{"id":"s-1","state":"pending","endpoint":"https://soma.example",\
        "user_code":"BCDF-2345","verification_url":"https://soma.example/oauth/device","expires_at":"2026-12-22T15:28:21.628605Z"}}
        """

    @Test func connectsThroughTheHostWithTheCredentialOnStdinOnly() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum", """
            /bin/cat > '\(f.root.path)/stdin'
            case "$5" in
            models) echo '{"version":1,"upstreams":["u"],"models":[{"upstream":"u","id":"m","efforts":["high"]}],"failures":[]}' ;;
            *) echo '\(Self.pending)' ;;
            esac
            """)
        let host = PersonalHostCommand(executable: tool, credential: Data("secret-credential".utf8))
        let prefix = ["host", "soma", "--credential-file", "-"]

        let signIn = try #require(try await host.connectSoma(endpoint: "https://soma.example").signIn)
        #expect(try f.arguments(of: "callosum") == prefix + ["connect", "https://soma.example"])
        #expect(try Data(contentsOf: f.root.appendingPathComponent("stdin")) == host.credential)
        #expect(signIn.isOpen)
        #expect(signIn.userCode == "BCDF-2345")
        #expect(signIn.approvalPage?.absoluteString == "https://soma.example/oauth/device")
        #expect(signIn.expiresAt != nil)

        _ = try await host.connectSoma(endpoint: nil)
        #expect(try f.arguments(of: "callosum") == prefix + ["connect"])
        _ = try await host.cancelSomaSignIn(id: "s-1")
        #expect(try f.arguments(of: "callosum") == prefix + ["cancel", "s-1"])
        _ = try await host.chooseSomaModel(.init(upstream: "u", model: "m"))
        #expect(try f.arguments(of: "callosum") == prefix + ["use", "u", "m"])
        _ = try await host.chooseSomaModel(.init(upstream: "u", model: "m", effort: .high))
        #expect(try f.arguments(of: "callosum") == prefix + ["use", "--effort", "high", "u", "m"])
        _ = try await host.chooseSomaModel(.init())
        #expect(try f.arguments(of: "callosum") == prefix + ["use", "--account-default"])
        _ = try await host.disconnectSoma()
        #expect(try f.arguments(of: "callosum") == prefix + ["disconnect"])
        #expect(try await host.models().models.map(\.id) == ["m"])
        #expect(try f.arguments(of: "callosum") == prefix + ["models"])
    }

    @Test func enrollsWithTheInvitationKeyAndDecodesTheUnversionedGrant() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let key = "sha256:" + String(repeating: "a", count: 64)
        let tool = try f.script("callosum", """
            /bin/cat > '\(f.root.path)/stdin'
            echo '{"id":"attempt","approval_id":"approval","thumbprint":"\(key)","expires_at":"2026-12-22T15:28:21.628605Z","credential_expires_at":0}'
            """)
        let host = PersonalHostCommand(executable: tool, credential: Data("secret-credential".utf8))
        let grant = try await host.enrollSoma(thumbprint: key)
        #expect(try f.arguments(of: "callosum") == ["host", "soma", "--credential-file", "-", "enroll", key])
        #expect(try Data(contentsOf: f.root.appendingPathComponent("stdin")) == host.credential)
        #expect(grant.thumbprint == key)
        #expect(grant.approvalID == "approval")
        #expect(grant.credentialExpiresAt == 0)
    }

    @Test(arguments: [
        ("https://soma.example/oauth/device?user_code=BCDF-2345", true),
        ("https://evil.example/oauth/device?user_code=BCDF-2345", false),
        ("https://soma.example/oauth/device?user_code=EVIL-2345", false),
    ])
    func fillsInTheCodeOnlyOnTheServersOwnPage(complete: String, trusted: Bool) async throws {
        let f = try Fixture()
        defer { f.remove() }
        let json = Self.pending.replacingOccurrences(of: #""expires_at""#, with: #""verification_url_complete":"\#(complete)","expires_at""#)
        let tool = try f.script("callosum", "echo '\(json)'")
        let signIn = try #require(try await PersonalHostCommand(executable: tool, credential: Data("x".utf8)).soma().signIn)
        #expect(signIn.approvalPage?.absoluteString == (trusted ? complete : "https://soma.example/oauth/device"))
        #expect(signIn.needsCodeTyped == !trusted)
    }

    @Test(arguments: ["file:///Applications/Calculator.app", "http://soma.example/oauth/device", "https://user@soma.example/", "https://evil.example/oauth/device", "callosum://x", ""])
    func opensOnlyWebPagesForApproval(page: String) async throws {
        let f = try Fixture()
        defer { f.remove() }
        let json = Self.pending.replacingOccurrences(of: "https://soma.example/oauth/device", with: page)
        let tool = try f.script("callosum", "echo '\(json)'")
        let status = try await PersonalHostCommand(executable: tool, credential: Data("x".utf8)).soma()
        #expect(status.signIn?.approvalPage == nil)
    }
}
