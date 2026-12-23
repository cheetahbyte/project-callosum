@testable import CallosumKit
import Foundation
import Testing

/// The explicit commands behind the background service settings. The scripts
/// stand in for the helpers; no service manager is contacted.
@Suite(.timeLimit(.minutes(1))) struct BackgroundServicesTests {
    private static let running = #"echo '{"installed":true,"running":true,"label":"dev.callosum.test"}'"#

    @Test func aCheckoutServiceIsManagedFromThatCheckout() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum", Self.running)
        let service = BackgroundCommand(executable: tool, target: .checkout(f.checkout.path))
        for action in ServiceAction.allCases {
            let status = try await service.perform(action)
            #expect(status == ServiceStatus(installed: true, running: true, label: "dev.callosum.test"))
            #expect(try f.arguments(of: "callosum") == ["runtime", action.rawValue])
            #expect(try f.directory(of: "callosum") == f.checkout.path)
        }
    }

    @Test func onlyInstallingTheHubNamesItsStateAndAddress() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum-computer", Self.running)
        let hub = BackgroundCommand(executable: tool, target: .hub(state: "/data dir/computers"))
        _ = try await hub.perform(.install, listen: ListenAddress("192.168.1.10:7777"))
        #expect(try f.arguments(of: "callosum-computer")
            == ["runtime", "install", "--state", "/data dir/computers", "--listen", "192.168.1.10:7777"])
        for action in ServiceAction.allCases where action != .install {
            _ = try await hub.perform(action)
            #expect(try f.arguments(of: "callosum-computer") == ["runtime", action.rawValue])
        }
    }

    @Test func theHubIsNeverInstalledWithoutAnAddress() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum-computer", Self.running)
        await #expect(throws: CommandError.self) {
            try await BackgroundCommand(executable: tool, target: .hub(state: "/s")).perform(.install)
        }
        #expect(throws: (any Error).self) { try f.arguments(of: "callosum-computer") }
    }

    @Test func theConnectorIsControlledButNotInstalledHere() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum-computer", Self.running)
        let connector = BackgroundCommand(executable: tool, target: .connector)
        await #expect(throws: CommandError.self) { try await connector.perform(.install) }
        #expect(throws: (any Error).self) { try f.arguments(of: "callosum-computer") }
        for action in ServiceAction.allCases where action != .install {
            _ = try await connector.perform(action)
            #expect(try f.arguments(of: "callosum-computer") == ["computer", action.rawValue])
        }
    }

    @Test func invitationsReachSetupOnStdinOnly() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum-computer", "cat > '\(f.root.path)/stdin'\n" + Self.running)
        let invitations = try #require(HubInvitations("  callosum-pair-1.one\r\n\n callosum-pair-1.two "))
        let status = try await BackgroundCommand(executable: tool, target: .connector).connect(invitations)
        #expect(status == ServiceStatus(installed: true, running: true, label: "dev.callosum.test"))
        #expect(try f.arguments(of: "callosum-computer") == ["setup", "--stdin"])
        #expect(try String(contentsOf: f.root.appendingPathComponent("stdin"), encoding: .utf8)
            == "callosum-pair-1.one\ncallosum-pair-1.two\n")
    }

    @Test func aRefusedSetupKeepsTheReasonWithoutTheInvitation() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum-computer", "read -r token; echo \"pairing failed for $token: no route\" >&2; exit 1")
        let invitations = try #require(HubInvitations("callosum-pair-1.secret"))
        await #expect(throws: CommandError.failed(status: 1, stderr: "pairing failed for [invitation]: no route\n")) {
            try await BackgroundCommand(executable: tool, target: .connector).connect(invitations)
        }
    }

    @Test func aHelperWithoutSetupAsksForAnUpdate() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum-computer", "echo 'Usage: a very long text' >&2; exit 2")
        let invitations = try #require(HubInvitations("callosum-pair-1.secret"))
        await #expect(throws: BackgroundError.unsupported("callosum-computer")) {
            try await BackgroundCommand(executable: tool, target: .connector).connect(invitations)
        }
    }

    /// A Personal Host invitation pasted here must not start a setup.
    @Test(arguments: ["", " \n ", "secret", "callosum-pair-", "callosum-pair-1.one secret"])
    func onlyAcceptsHubInvitations(_ text: String) {
        #expect(HubInvitations(text) == nil)
    }

    @Test func hubInvitationsAreNotPartOfAnyDescription() throws {
        let invitations = try #require(HubInvitations("callosum-pair-1.secret"))
        var dumped = ""
        dump(invitations, to: &dumped)
        for text in ["\(invitations)", String(reflecting: invitations), dumped] { #expect(!text.contains("secret")) }
    }

    @Test(arguments: ["", "{}", #"{"installed":true,"running":true}"#, "[]"])
    func anAnswerWithoutACompleteStatusIsAnError(_ answer: String) async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum", "echo '\(answer)'")
        await #expect(throws: BackgroundError.unreadable) {
            try await BackgroundCommand(executable: tool, target: .checkout(f.checkout.path)).perform(.status)
        }
    }

    @Test func aHelperWithoutServicesAsksForAnUpdate() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum", "echo 'Usage: a very long text' >&2; exit 2")
        await #expect(throws: BackgroundError.unsupported("callosum")) {
            try await BackgroundCommand(executable: tool, target: .checkout(f.checkout.path)).perform(.status)
        }
    }

    @Test func aRefusalKeepsTheCommandsReason() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum", "echo 'callosum: another host serves this checkout' >&2; exit 1")
        await #expect(throws: CommandError.failed(status: 1, stderr: "callosum: another host serves this checkout\n")) {
            try await BackgroundCommand(executable: tool, target: .checkout(f.checkout.path)).perform(.install)
        }
    }

    @Test(arguments: ["127.0.0.1:7777", "192.168.1.10:1", "[fd00::1]:65535", " 10.0.0.2:7777 "])
    func acceptsASpecificAddress(_ text: String) {
        #expect(ListenAddress(text)?.text == text.trimmingCharacters(in: .whitespaces))
    }

    /// The hub refuses to invite Computers to a wildcard address or port 0.
    @Test(arguments: ["", ":7777", "7777", "0.0.0.0:7777", "[::]:7777", "10.0.0.2", "10.0.0.2:0", "10.0.0.2:65536",
                      "10.0.0.2:+1", "mini.local:7777", "fd00::1:7777", "10.0.0.2:7777 --x", "[10.0.0.2]:7777"])
    func refusesAnAddressAComputerCannotDial(_ text: String) {
        #expect(ListenAddress(text) == nil)
    }

    @Test func listsPairedComputers() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum-computer", """
            echo '[{"id":"c-1","name":"mini","fingerprint":"ab","connected":true,"capabilities":[{"name":"process.shell","workspace":"work","read_only":false}]},{"id":"c-2","name":"old","fingerprint":"cd","connected":false,"capabilities":null}]'
            """)
        let computers = try await ComputerHubCommand(executable: tool, state: "/s").computers()
        #expect(computers == [
            PairedComputer(id: "c-1", name: "mini", connected: true, capabilities: [.init(name: "process.shell", workspace: "work")]),
            PairedComputer(id: "c-2", name: "old", connected: false, capabilities: nil),
        ])
        #expect(try f.arguments(of: "callosum-computer") == ["runtime", "computers", "--state", "/s"])
    }

    @Test func anInvitationIsNotPartOfAnyDescription() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum-computer", "echo secret-token")
        let invitation = try await ComputerHubCommand(executable: tool, state: "/s").invite("-mini")
        #expect(invitation.token == "secret-token")
        #expect(try f.arguments(of: "callosum-computer") == ["runtime", "pair", "--state", "/s", "--name", "-mini"])
        var dumped = ""
        dump(invitation, to: &dumped)
        for text in ["\(invitation)", String(reflecting: invitation), dumped] { #expect(!text.contains("secret")) }
    }

    @Test func anUnusableInvitationIsNotQuoted() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum-computer", "echo secret one; echo secret two")
        await #expect(throws: BackgroundError.unreadable) {
            try await ComputerHubCommand(executable: tool, state: "/s").invite("mini")
        }
    }

    @Test func revokesExactlyOneComputer() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum-computer", "echo 'revoked c-1'")
        try await ComputerHubCommand(executable: tool, state: "/s").revoke("c-1")
        #expect(try f.arguments(of: "callosum-computer") == ["runtime", "revoke", "--state", "/s", "--computer", "c-1"])
    }

    @Test func theComputerHelperIsOnlyFoundNextToCallosum() throws {
        let f = try Fixture()
        defer { f.remove() }
        let callosum = try f.script("callosum", in: "bin", "")
        #expect(BinaryLocator.computerTool(nextTo: callosum) == nil)
        let helper = try f.script("callosum-computer", in: "bin", "")
        #expect(BinaryLocator.computerTool(nextTo: callosum)?.path == helper.path)
    }
}
