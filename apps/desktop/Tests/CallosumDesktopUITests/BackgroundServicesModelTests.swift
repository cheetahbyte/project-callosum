import CallosumKit
@testable import CallosumDesktopUI
import AppKit
import Foundation
import Testing

/// The Background Services settings against stand-in helpers that keep their
/// service state in files. Nothing here reaches a service manager or network.
@Suite(.timeLimit(.minutes(1))) @MainActor struct BackgroundServicesModelTests {
    @Test func openingThePageOnlyReads() async throws {
        let h = try await Harness()
        defer { h.remove() }
        await h.services.refresh().value
        #expect(h.services.runtime?.status.value?.installed == false)
        #expect(h.services.hub?.status.value?.installed == false)
        #expect(h.services.connector?.status.value?.installed == false)
        #expect(Set(h.calls().map { $0.split(separator: " ").dropFirst().first ?? "" }) == ["status", "computers"])
    }

    @Test func installingTheCheckoutHostMakesTheAppUseIt() async throws {
        let h = try await Harness()
        defer { h.remove() }
        #expect(h.app.runMode == .local)
        try h.fixture.bridge()
        try h.fixture.write("", to: "host-follows-service")
        await h.perform(.install, on: h.services.runtime)
        #expect(h.services.runtime?.status.value?.running == true)
        #expect(h.app.runMode == .hosted)
        await h.perform(.stop, on: h.services.runtime)
        #expect(h.services.runtime?.status.value == ServiceStatus(installed: true, running: false, label: "test.checkout"))
        #expect(h.app.runMode == .local)
    }

    @Test func aRunningServiceIsNotTakenForAnAnsweringHost() async throws {
        let h = try await Harness()
        defer { h.remove() }
        await h.perform(.install, on: h.services.runtime)
        #expect(h.services.runtime?.status.value?.running == true)
        #expect(h.app.hostAvailability.host == nil && h.app.runMode == .local)
        await h.perform(.install, on: h.services.hub, listen: "10.0.0.2:7777")
        #expect(h.services.hub?.status.value?.running == true)
        #expect(h.services.computers?.isAnswering == false)
    }

    @Test func aConfirmedChangeKeepsItsCheckout() async throws {
        let h = try await Harness()
        defer { h.remove() }
        let other = h.fixture.root.appendingPathComponent("other")
        try FileManager.default.createDirectory(at: other, withIntermediateDirectories: true)
        let shown = try #require(h.services.runtime)
        let change = ServiceChange(command: shown.command, action: .install)
        #expect(change.message.contains(h.fixture.checkout.path))
        await h.app.selectCheckout(Checkout(path: other.path)).value
        await h.services.perform(change).value
        #expect(h.calls().contains("runtime install @checkout"))
        #expect(!h.calls().contains("runtime install @other"))
        // The checkout shown now has its own, unread status.
        #expect(h.services.runtime?.status == .idle)
        await h.services.refresh().value
        #expect(h.services.runtime?.status.value?.installed == false)
    }

    @Test func aFailedRefreshReplacesTheOldStatus() async throws {
        let h = try await Harness()
        defer { h.remove() }
        await h.perform(.install, on: h.services.runtime)
        try h.fixture.write("", to: "status.broken")
        await h.services.refresh().value
        guard case .failed(let reason) = h.services.runtime?.status else { Issue.record("kept a stale status"); return }
        #expect(reason.contains("service manager unavailable"))
    }

    @Test func aRefusedInstallShowsWhyAndTheStatusThatHolds() async throws {
        let h = try await Harness()
        defer { h.remove() }
        try h.fixture.write("", to: "install.refused")
        await h.perform(.install, on: h.services.runtime)
        #expect(h.services.runtime?.failure?.contains("another host serves this checkout") == true)
        #expect(h.services.runtime?.status.value?.installed == false)
        #expect(h.services.runtime?.action == nil)
    }

    @Test func aServiceThatDoesNotStayUpIsReported() async throws {
        let h = try await Harness()
        defer { h.remove() }
        try h.fixture.write("", to: "crashes")
        await h.perform(.install, on: h.services.runtime)
        #expect(h.services.runtime?.failure?.contains("isn’t running") == true)
    }

    @Test func leavingThePageDoesNotInterruptAChange() async throws {
        let h = try await Harness()
        defer { h.remove() }
        try h.fixture.write("", to: "install.hold")
        let runtime = try #require(h.services.runtime)
        let change = ServiceChange(command: runtime.command, action: .install)
        let view = Task { await h.services.perform(change).value }
        await until { h.calls().contains("runtime install @checkout") }
        // A refresh during the change must not report the state before it.
        await h.services.refresh().value
        #expect(runtime.action == .install && runtime.status.value == nil)
        // Neither does a second click start a second change.
        await h.services.perform(ServiceChange(command: runtime.command, action: .uninstall)).value
        view.cancel()
        h.services.leave()
        try FileManager.default.removeItem(at: h.fixture.root.appendingPathComponent("install.hold"))
        await until { runtime.action == nil }
        #expect(h.services.runtime === runtime && runtime.status.value?.running == true)
        #expect(!h.calls().contains("runtime uninstall @checkout"))
    }

    @Test func aCancelledRefreshReportsNothing() async throws {
        let h = try await Harness()
        defer { h.remove() }
        try h.fixture.write("", to: "status.hold")
        let runtime = try #require(h.services.runtime)
        let refresh = h.services.refresh()
        await until { h.calls().contains("runtime status @checkout") }
        h.services.leave()
        await refresh.value
        #expect(runtime.status == .loading && runtime.failure == nil)
        #expect(h.services.runtime?.status == .idle)
    }

    @Test func theHubUsesTheDataDirectoryAndTheEnteredAddress() async throws {
        let h = try await Harness()
        defer { h.remove() }
        await h.perform(.install, on: h.services.hub, listen: "10.0.0.2:7777")
        #expect(h.calls().contains("runtime install --state \(h.fixture.root.path)/data/computers --listen 10.0.0.2:7777 @"))
    }

    @Test func openingAPortAndInterruptingWorkAreExplained() throws {
        let checkout = BackgroundCommand(executable: URL(fileURLWithPath: "/c"), target: .checkout("/work/app"))
        let hub = BackgroundCommand(executable: URL(fileURLWithPath: "/h"), target: .hub(state: "/data/computers"))
        let connector = BackgroundCommand(executable: URL(fileURLWithPath: "/h"), target: .connector)
        let install = ServiceChange(command: hub, action: .install, listen: ListenAddress("10.0.0.2:7777")).message
        #expect(install.contains("10.0.0.2:7777") && install.contains("network"))
        #expect(ServiceChange(command: hub, action: .start).message.contains("network"))
        #expect(ServiceChange(command: checkout, action: .install).message.contains("no network port"))
        #expect(ServiceChange(command: checkout, action: .install).message.contains("SOMA_"))
        for action in [ServiceAction.stop, .restart, .uninstall] {
            let message = ServiceChange(command: checkout, action: action).message
            #expect(message.contains("/work/app") && message.contains("interrupt"))
            #expect(ServiceChange(command: hub, action: action).message.contains("disconnect"))
            #expect(ServiceChange(command: connector, action: action).message.contains("disconnect"))
        }
        for command in [checkout, hub, connector] {
            #expect(ServiceChange(command: command, action: .uninstall).message.contains("kept"))
        }
    }

    @Test func connectingThisMacThenAnotherHubKeepsOneConnector() async throws {
        let h = try await Harness()
        defer { h.remove() }
        await h.services.refresh().value
        let connector = try #require(h.services.connector)
        #expect(await connector.connect(try h.invitations("one")).value)
        #expect(connector.status.value == ServiceStatus(installed: true, running: true, label: "test.connector"))
        #expect(await connector.connect(try h.invitations("two")).value)
        #expect(connector.failure == nil && connector.action == nil)
        #expect(h.received() == ["callosum-pair-1.one", "callosum-pair-1.two"])
        #expect(h.calls().filter { $0.hasPrefix("setup") } == ["setup --stdin @", "setup --stdin @"])
    }

    @Test func aFailedSetupKeepsTheConnectorThatRuns() async throws {
        let h = try await Harness()
        defer { h.remove() }
        let connector = try #require(h.services.connector)
        _ = await connector.connect(try h.invitations("first")).value
        let before = try #require(connector.status.value)
        try h.fixture.write("", to: "setup.refused")
        #expect(await connector.connect(try h.invitations("one")).value == false)
        #expect(connector.failure?.contains("cannot reach the hub") == true)
        #expect(connector.failure?.contains("may already have accepted") == false)
        #expect(connector.status.value == before && before.running)
    }

    @Test func anUnclearSetupSaysTheInvitationMayBeUsed() async throws {
        let h = try await Harness()
        defer { h.remove() }
        try h.fixture.write("", to: "setup.garbled")
        let connector = try #require(h.services.connector)
        #expect(await connector.connect(try h.invitations("one")).value == false)
        #expect(connector.failure?.contains("may already have accepted") == true)
    }

    @Test func leavingThePageDoesNotInterruptConnecting() async throws {
        let h = try await Harness()
        defer { h.remove() }
        try h.fixture.write("", to: "setup.hold")
        let connector = try #require(h.services.connector)
        let work = connector.connect(try h.invitations("one"))
        await until { h.calls().contains("setup --stdin @") }
        #expect(await connector.connect(try h.invitations("two")).value == false)
        h.services.leave()
        try FileManager.default.removeItem(at: h.fixture.root.appendingPathComponent("setup.hold"))
        #expect(await work.value)
        #expect(h.services.connector === connector && connector.status.value?.running == true)
        #expect(h.received() == ["callosum-pair-1.one"])
    }

    @Test func sharingThisMacIsExplainedBeforeItIsConfirmed() async throws {
        let h = try await Harness()
        defer { h.remove() }
        let connector = try #require(h.services.connector)
        await h.services.refresh().value
        let first = SharingRequest(connector: connector, invitations: try h.invitations("one"))
        for text in ["run commands", "as your user", "outside", "when you log in", "Work"] { #expect(first.message.contains(text)) }
        _ = await connector.connect(first.invitations).value
        let second = SharingRequest(connector: connector, invitations: try h.invitations("two"))
        #expect(second.title.contains("another hub"))
        for text in ["run commands", "as your user", "outside", "are kept", "interrupt"] { #expect(second.message.contains(text)) }
    }

    @Test func invitesThenRevokesTheChosenComputer() async throws {
        let h = try await Harness()
        defer { h.remove() }
        try h.answerWithComputers()
        await h.services.refresh().value
        let computers = try #require(h.services.computers)
        #expect(computers.summary == "Answering. 1 of 2 computers connected.")
        await computers.invite("studio").value
        #expect(computers.invitation?.name == "studio")
        #expect(h.calls().allSatisfy { !$0.contains("secret-token") })
        let mini = try #require(computers.list.value?.first)
        await computers.revoke(mini).value
        #expect(h.calls().contains("runtime revoke --state \(h.fixture.root.path)/data/computers --computer c-1 @"))
        #expect(computers.list.value?.map(\.id) == ["c-2"])
    }

    @Test func aFailedRevokeIsNotShownAsRevoked() async throws {
        let h = try await Harness()
        defer { h.remove() }
        try h.answerWithComputers()
        await h.services.refresh().value
        let computers = try #require(h.services.computers)
        try h.fixture.write("", to: "revoke.refused")
        await computers.revoke(try #require(computers.list.value?.first)).value
        #expect(computers.failure?.contains("cannot save") == true)
        #expect(computers.list.value?.map(\.id) == ["c-1", "c-2"])
    }

    @Test func anUnreachableHubKeepsNoOldInventory() async throws {
        let h = try await Harness()
        defer { h.remove() }
        try h.answerWithComputers()
        await h.services.refresh().value
        try FileManager.default.removeItem(at: h.fixture.root.appendingPathComponent("computers.json"))
        await h.services.refresh().value
        #expect(h.services.computers?.list.value == nil && h.services.computers?.isAnswering == false)
    }

    @Test func anInvitationIsForgottenOnExpiryLeavingAndHubChanges() async throws {
        let h = try await Harness()
        defer { h.remove() }
        try h.answerWithComputers()
        let computers = try #require(h.services.computers)
        await computers.invite("a", lifetime: .milliseconds(30)).value
        await until { computers.invitation == nil }
        #expect(computers.invitation == nil)

        await computers.invite("b").value
        #expect(computers.invitation != nil)
        await h.perform(.restart, on: h.services.hub)
        #expect(computers.invitation == nil)

        await computers.invite("c").value
        h.services.leave()
        #expect(computers.invitation == nil)

        // A token that arrives after the page was left is dropped.
        try h.fixture.write("", to: "pair.hold")
        let reopened = try #require(h.services.computers)
        let late = reopened.invite("d")
        await until { h.calls().contains { $0.contains("--name d") } }
        h.services.leave()
        try FileManager.default.removeItem(at: h.fixture.root.appendingPathComponent("pair.hold"))
        await late.value
        #expect(reopened.invitation == nil)
    }

    @Test func aCopiedInvitationStaysOnThisMacAndOutOfClipboardHistory() {
        let board = NSPasteboard(name: .init("callosum-test-\(UUID().uuidString)"))
        defer { board.releaseGlobally() }
        ComputerInvitation(name: "mini", token: PairingInvitation(token: "secret-token"), expires: .now).copy(to: board)
        #expect(board.string(forType: .string) == "secret-token")
        #expect(board.types?.contains(.init("org.nspasteboard.ConcealedType")) == true)
    }

    @Test func withoutTheComputerHelperOnlyTheCheckoutCanBeManaged() async throws {
        let h = try await Harness(computerTool: false)
        defer { h.remove() }
        await h.services.refresh().value
        #expect(h.services.runtime?.status.value?.installed == false)
        #expect(h.services.hub == nil && h.services.connector == nil && h.services.computers == nil)
    }

    private func until(_ condition: @MainActor () -> Bool) async {
        let deadline = ContinuousClock.now + .seconds(5)
        while !condition(), ContinuousClock.now < deadline { try? await Task.sleep(for: .milliseconds(10)) }
    }

    @MainActor private struct Harness {
        let fixture: Fixture
        let app: AppModel
        private let suite: String
        var services: BackgroundServicesModel { app.background }

        init(computerTool: Bool = true) async throws {
            let f = try Fixture()
            fixture = f
            // Services keep `<role>.installed` and `<role>.running`. Calls are
            // logged with the checkout they ran in, or nothing outside one.
            let service = #"""
                root='\#(f.root.path)'
                here=''
                case "$(pwd -P)" in "$root"/*) here=$(basename "$(pwd -P)") ;; esac
                log() { echo "$* @$here" >> "$root/calls"; }
                hold() { while [ -f "$root/$1.hold" ] && [ -d "$root" ]; do /bin/sleep 0.02; done; }
                manage() {
                  name=$1; action=$2
                  hold "$action"
                  if [ "$action" = status ] && [ -f "$root/status.broken" ]; then echo 'service manager unavailable' >&2; exit 1; fi
                  if [ -f "$root/$action.refused" ]; then echo 'another host serves this checkout' >&2; exit 1; fi
                  case "$action" in
                  install) : > "$root/$name.installed"; [ -f "$root/crashes" ] || : > "$root/$name.running" ;;
                  start|restart) : > "$root/$name.running" ;;
                  stop) rm -f "$root/$name.running" ;;
                  uninstall) rm -f "$root/$name.running" "$root/$name.installed" ;;
                  esac
                  installed=false; running=false
                  [ -f "$root/$name.installed" ] && installed=true
                  [ -f "$root/$name.running" ] && running=true
                  echo "{\"installed\":$installed,\"running\":$running,\"label\":\"test.$name\"}"
                }
                """#
            let tool = try f.script("callosum", service + #"""

                case "$1 $2" in
                'runtime '*) log "$@"; manage "$here" "$2" ;;
                'host bridge')
                  if [ -f "$root/host-follows-service" ]; then
                    if [ -f "$root/$here.running" ]; then : > "$root/host"; else rm -f "$root/host"; fi
                    exec "$root/bridge"
                  fi
                  cat > /dev/null
                  echo '{"version":1,"error":{"code":"unavailable","message":"No host serves this checkout."}}'; exit 1 ;;
                'read conversations') echo '{"version":1,"conversations":[]}' ;;
                *) exit 2 ;;
                esac
                """#)
            if computerTool {
                try f.script("callosum-computer", service + #"""

                    log "$@"
                    list="$root/computers.json"
                    case "$1 $2" in
                    'runtime computers')
                      [ -f "$list" ] || { echo "Start 'callosum-computer runtime serve' first." >&2; exit 1; }
                      cat "$list" ;;
                    'runtime pair') hold pair; echo secret-token ;;
                    'runtime revoke')
                      if [ -f "$root/revoke.refused" ]; then echo 'cannot save computers' >&2; exit 1; fi
                      echo '[{"id":"c-2","name":"old","fingerprint":"cd","connected":false,"capabilities":null}]' > "$list"
                      echo "revoked $6" ;;
                    'runtime '*) manage hub "$2" ;;
                    'computer '*) manage connector "$2" ;;
                    'setup --stdin')
                      cat >> "$root/received"
                      hold setup
                      if [ -f "$root/setup.refused" ]; then echo 'cannot reach the hub' >&2; exit 1; fi
                      if [ -f "$root/setup.garbled" ]; then echo paired; exit 0; fi
                      manage connector install ;;
                    esac
                    """#)
            }
            suite = "callosum-background-\(UUID().uuidString)"
            let defaults = UserDefaults(suiteName: suite)!
            app = AppModel(defaults: defaults, environment: [
                "CALLOSUM_BIN": tool.path, "PATH": "", "CALLOSUM_HOME": f.root.appendingPathComponent("data").path,
            ], hostReconnectDelay: .milliseconds(10))
            await app.selectCheckout(Checkout(path: f.checkout.path)).value
        }

        func perform(_ action: ServiceAction, on service: BackgroundService?, listen: String? = nil) async {
            guard let service else { Issue.record("no service"); return }
            await services.perform(ServiceChange(command: service.command, action: action, listen: listen.flatMap(ListenAddress.init))).value
        }

        func answerWithComputers() throws {
            try fixture.write(#"[{"id":"c-1","name":"mini","fingerprint":"ab","connected":true,"capabilities":[]},{"id":"c-2","name":"old","fingerprint":"cd","connected":false,"capabilities":null}]"#, to: "computers.json")
        }

        func invitations(_ name: String) throws -> HubInvitations {
            try #require(HubInvitations("callosum-pair-1.\(name)"))
        }

        /// The invitations setup read from stdin.
        func received() -> [String] { lines("received") }

        func calls() -> [String] { lines("calls") }

        private func lines(_ name: String) -> [String] {
            ((try? String(contentsOf: fixture.root.appendingPathComponent(name), encoding: .utf8)) ?? "")
                .split(separator: "\n").map(String.init)
        }

        func remove() {
            fixture.remove()
            UserDefaults.standard.removePersistentDomain(forName: suite)
        }
    }
}
