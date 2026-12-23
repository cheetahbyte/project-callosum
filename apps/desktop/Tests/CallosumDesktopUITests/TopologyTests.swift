import CallosumKit
@testable import CallosumDesktopUI
import Foundation
import Testing

/// The topology against stand-in commands that log every call. Nothing here
/// reaches a service manager, network or Keychain.
@Suite(.timeLimit(.minutes(1))) @MainActor struct TopologyTests {
    @Test func aNewMacShowsOnlyItselfAndWhatCanBeAdded() async throws {
        let h = try await Harness(paired: [])
        defer { h.remove() }
        await h.refresh()
        let map = h.map
        #expect(map.nodes.map(\.id) == [.thisMac])
        #expect(map.canPairHost && map.canAddComputer && map.computersNote == nil)
    }

    @Test func showsOnlyRuntimesAndComputers() async throws {
        let h = try await Harness()
        defer { h.remove() }
        try h.fixture.write(Harness.computers, to: "computers.json")
        await h.refresh()
        let map = h.map
        #expect(map.nodes.map(\.id) == [.thisMac, .host("box-a:1"), .host("box-b:1"), .computer("c-1"), .computer("c-2")])
        #expect(map.node(.host("box-a:1"))?.state == .connected)
        #expect(map.node(.host("box-a:1"))?.summary == "Runs Ada")
        #expect(map.computersNote == nil)
        #expect(map.node(.host("box-a:1"))?.facts == [.init(name: "Assistants", value: "Ada")])
        #expect(map.node(.computer("c-1"))?.state == .connected)
        #expect(map.node(.computer("c-1"))?.summary == "Files, Shell, Desktop")
        #expect(map.node(.computer("c-2"))?.state == .unreachable)
    }

    @Test func thisMacIsBothARuntimeAndAComputer() async throws {
        let h = try await Harness(paired: [])
        defer { h.remove() }
        await h.refresh()
        let others = "Agents on other runtimes"
        #expect(h.map.node(.thisMac)?.summary == "Runtime and computer")
        #expect(h.map.node(.thisMac)?.facts.contains(.init(name: "Agents on this Mac", value: "Use its files and shell")) == true)
        #expect(h.map.node(.thisMac)?.facts.last == .init(name: others, value: "Can use it only if you share it"))
        try h.fixture.write("", to: "running")
        await h.refresh()
        #expect(h.map.node(.thisMac)?.facts.last == .init(name: others, value: "Can use it if you connected their runtime"))
    }

    @Test func anUnreachableHostIsMarkedAndRecovers() async throws {
        let h = try await Harness()
        defer { h.remove() }
        await h.refresh()
        try h.fixture.write("", to: "box-a.offline")
        await h.refresh()
        #expect(h.map.node(.host("box-a:1"))?.state == .unreachable)
        #expect(h.map.node(.host("box-a:1"))?.problem?.contains("host unreachable") == true)
        #expect(h.map.node(.host("box-b:1"))?.state == .connected)
        try h.delete("box-a.offline")
        await h.refresh()
        #expect(h.map.node(.host("box-a:1"))?.state == .connected)
    }

    @Test func aRunningProcessThatDoesNotAnswerIsNotConnected() async throws {
        let h = try await Harness(paired: [])
        defer { h.remove() }
        try h.fixture.write("", to: "running")
        await h.refresh()
        #expect(h.map.computersNote == "Computer hub isn’t answering")
        #expect(h.map.node(.checkout)?.state == .unreachable)
    }

    @Test func aCheckoutHostThatStopsAnsweringIsNoticed() async throws {
        let h = try await Harness(paired: [])
        defer { h.remove() }
        try h.fixture.bridge()
        try h.fixture.write("", to: "running")
        try h.fixture.write("", to: "host")
        await h.refresh()
        #expect(h.map.node(.checkout)?.state == .connected)
        // Its process keeps running.
        try h.delete("host")
        await h.refresh()
        #expect(h.map.node(.checkout)?.state != .connected)
    }

    @Test func workIsMarkedOnlyWhileAFollowedReplyRuns() async throws {
        let h = try await Harness()
        defer { h.remove() }
        await h.refresh()
        #expect(h.working.isEmpty)
        let host = try #require(h.app.personalHosts.host("box-a:1"))
        await h.app.openHostedChat("assistant-1", on: host).value
        let chat = try #require(h.app.standaloneChat)
        chat.draft = "Long"
        let reply = chat.send()
        await until { !h.working.isEmpty }
        #expect(h.working == [.host("box-a:1")])
        #expect(h.map.node(.host("box-a:1"))?.summary == "Ada working…")
        try h.fixture.write("", to: "finished")
        await reply.value
        await until { h.working.isEmpty }
        #expect(h.working.isEmpty)
    }

    @Test func refreshingOnlyReads() async throws {
        let h = try await Harness()
        defer { h.remove() }
        try h.fixture.write(Harness.computers, to: "computers.json")
        await h.refresh()
        let calls = Set(h.calls())
        #expect(calls.contains("host assistant list") && calls.contains("computer hub computers"))
        #expect(calls.isSubset(of: ["host assistant list", "host bridge", "runtime status", "computer hub status", "computer hub computers", "computer status"]), "\(calls)")
    }

    @Test func noTwoNodesShareAPlace() async throws {
        let h = try await Harness()
        defer { h.remove() }
        for hasComputers in [false, true] {
            if hasComputers { try h.fixture.write(Harness.computers, to: "computers.json") }
            await h.refresh()
            let map = h.map, places = map.positions
            #expect(Set(places.keys) == Set(map.nodes.map(\.id)))
            for column in -1...1 {
                let rows = places.values.filter { $0.column == column }.map(\.row).sorted()
                #expect(rows.allSatisfy { $0 >= 0 })
                #expect(zip(rows, rows.dropFirst()).allSatisfy { $1 - $0 >= 1 }, "column \(column): \(rows)")
            }
        }
    }

    private func until(_ condition: @MainActor () -> Bool) async {
        let deadline = ContinuousClock.now + .seconds(5)
        while !condition(), ContinuousClock.now < deadline { try? await Task.sleep(for: .milliseconds(10)) }
    }

    private struct Credentials: HostCredentialStore {
        let hosts: [String]
        func addresses() throws -> [String] { hosts }
        func credential(for address: String) throws -> Data { Data(address.utf8) }
        func save(_: HostEnrollment) throws {}
        func remove(_: String) throws {}
    }

    @MainActor private struct Harness {
        static let computers = #"[{"id":"c-1","name":"mini","fingerprint":"ab","connected":true,"capabilities":[{"name":"fs.read","workspace":"Work"},{"name":"fs.edit","workspace":"Work"},{"name":"process.shell","workspace":"Work"},{"name":"desktop.control","workspace":""}]},{"id":"c-2","name":"vm","fingerprint":"cd","connected":false,"capabilities":null}]"#

        let fixture: Fixture
        let app: AppModel
        private let suite = "callosum-topology-\(UUID().uuidString)"
        var map: Topology { Topology(app) }
        var working: Set<Topology.Node.ID> { Set(map.nodes.filter(\.isWorking).map(\.id)) }

        init(paired: [String] = ["box-a:1", "box-b:1"]) async throws {
            let f = try Fixture()
            fixture = f
            let service = #"""
                root='\#(f.root.path)'
                status() {
                  if [ -f "$root/running" ]; then echo '{"installed":true,"running":true,"label":"t"}'
                  else echo '{"installed":false,"running":false,"label":"t"}'; fi
                }
                """#
            let tool = try f.script("callosum", service + #"""

                case "$1 $2" in
                'host assistant')
                  echo "$1 $2 $5" >> "$root/calls"
                  host=$(/bin/cat); host=${host%:1}
                  if [ -f "$root/$host.offline" ]; then echo 'callosum: host unreachable' >&2; exit 1; fi
                  case "$2 $5" in
                  'assistant list') echo '{"version":1,"assistants":[{"id":"assistant-1","name":"Ada","created":"2026-12-20T10:00:00Z"}]}' ;;
                  'assistant chat-show') echo '{"version":1,"id":"c","turns":[]}' ;;
                  'assistant chat')
                    printf 'conversation=c run=run-1\nstate=streaming\n' >&2
                    while [ -d "$root" ] && [ ! -f "$root/finished" ]; do /bin/sleep 0.01; done
                    echo 'run=run-1 outcome=completed' >&2 ;;
                  *) exit 8 ;;
                  esac ;;
                'host bridge')
                  echo "$1 $2" >> "$root/calls"
                  [ ! -x "$root/bridge" ] || exec "$root/bridge"
                  /bin/cat > /dev/null
                  echo '{"version":1,"error":{"code":"unavailable","message":"No host serves this checkout."}}'; exit 1 ;;
                'computer hub')
                  echo "$1 $2 $3" >> "$root/calls"
                  if [ "$3" = computers ]; then
                      [ -f "$root/computers.json" ] || { echo 'hub not answering' >&2; exit 1; }
                      /bin/cat "$root/computers.json"
                  else
                      status
                  fi ;;
                'computer '*) echo "$1 $2" >> "$root/calls"; status ;;
                'runtime '*) echo "$1 $2" >> "$root/calls"; status ;;
                'read conversations') echo '{"version":1,"conversations":[]}' ;;
                'read '*) exit 2 ;;
                *) echo "$1" >> "$root/calls"; exit 2 ;;
                esac
                """#)
            app = AppModel(defaults: UserDefaults(suiteName: suite)!, environment: [
                "CALLOSUM_BIN": tool.path, "PATH": "", "CALLOSUM_HOME": f.root.appendingPathComponent("data").path,
            ], hostReconnectDelay: .milliseconds(10), hostCredentials: Credentials(hosts: paired))
            await app.personalHosts.reload().value
            await app.selectCheckout(Checkout(path: f.checkout.path)).value
        }

        func refresh() async {
            await app.refreshLocalTopology()
            await app.refreshRemoteTopology()
        }

        func delete(_ name: String) throws { try FileManager.default.removeItem(at: fixture.root.appendingPathComponent(name)) }

        func calls() -> [String] {
            ((try? String(contentsOf: fixture.root.appendingPathComponent("calls"), encoding: .utf8)) ?? "")
                .split(separator: "\n").map(String.init)
        }

        func remove() {
            app.personalHosts.detach()
            fixture.remove()
            UserDefaults.standard.removePersistentDomain(forName: suite)
        }
    }
}
