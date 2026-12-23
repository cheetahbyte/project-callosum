import CallosumDesktopUI
import CallosumKit
import Foundation
import Testing

/// What `scripts/desktop-hosted-e2e.py` prepared: the real command, a
/// checkout served by a real durable host, and a loopback provider whose
/// requests wait for `release-N` in `gates` and mark `arrived-N` there.
/// Absent, the suite is skipped.
private struct Prepared: Decodable {
    let callosum, git, checkout, gates: String
    let start, startAnswer, `continue`, continueAnswer, cancel: String

    static let file = ProcessInfo.processInfo.environment["CALLOSUM_DESKTOP_HOSTED_E2E"]

    static func load() throws -> Prepared {
        try JSONDecoder().decode(Prepared.self, from: Data(contentsOf: URL(fileURLWithPath: try #require(file))))
    }

    func gate(_ name: String) -> URL { URL(fileURLWithPath: gates).appendingPathComponent(name) }
}

@MainActor
private func eventually(_ seconds: Int = 60, _ condition: () -> Bool) async -> Bool {
    let deadline = ContinuousClock.now + .seconds(seconds)
    while !condition() {
        if ContinuousClock.now > deadline { return false }
        try? await Task.sleep(for: .milliseconds(20))
    }
    return true
}

/// The app model against a real host through `callosum host bridge`.
@MainActor
@Suite(.enabled(if: Prepared.file != nil, "set by scripts/desktop-hosted-e2e.py"), .serialized)
struct HostedEndToEndTests {
    @Test func startDetachReattachContinueAndStopThroughTheHost() async throws {
        let p = try Prepared.load()
        let suite = "callosum-desktop-hosted-e2e-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        var environment = ProcessInfo.processInfo.environment
        environment["CALLOSUM_BIN"] = p.callosum
        environment["PATH"] = ""
        let checkout = Checkout(path: p.checkout)
        func session() -> AppModel {
            AppModel(defaults: defaults, environment: environment, git: URL(fileURLWithPath: p.git))
        }
        func arrived(_ number: Int) -> Bool {
            FileManager.default.fileExists(atPath: p.gate("arrived-\(number)").path)
        }

        // First session: the start runs in the host and waits in the provider.
        var first: AppModel? = session()
        await first!.selectCheckout(checkout, detail: .newConversation).value
        #expect(first!.hostAvailability.host?.durable == true)
        #expect(first!.hostAvailability.host != nil)
        first!.draft = p.start
        let starting = try #require(first!.requestFollowUp())
        #expect(await eventually { arrived(1) })
        #expect(await eventually { first!.composerHostedRun?.connection == .following })
        let started = try #require(first!.composerHostedRun)
        let runID = try #require(started.runID)
        let conversation = try #require(started.conversationID)
        let requestID = try #require(started.requestID)
        #expect(started.isActive)

        // Quitting stops only the following; the run stays in the host.
        first!.detachHostedRuns()
        await starting.value
        first = nil
        let bridge = HostBridge(executable: URL(fileURLWithPath: p.callosum), checkout: checkout.url)
        #expect(try await bridge.activeRuns().map(\.runID) == [runID])
        let resent = try await bridge.start(requestID: requestID, prompt: p.start)
        #expect(resent.duplicate)
        #expect(resent.run.runID == runID)

        // A new session finds the run, follows it, and sees it end.
        let second = session()
        await second.selectCheckout(checkout, detail: .conversation(conversation)).value
        let found = try #require(second.composerHostedRun)
        #expect(found.runID == runID)
        #expect(found.text == nil)
        #expect(await eventually { second.hostedRun(found.id)?.connection == .following })
        try Data().write(to: p.gate("release-1"))
        #expect(await eventually { second.hostedRun(found.id)?.hasEnded == true })
        #expect(second.hostedRun(found.id)?.answer == p.startAnswer)
        #expect(second.hostedRun(found.id)?.result?.outcome == "completed")
        #expect(await eventually { second.turns.value?.map(\.prompt) == [p.start] })

        // The conversation continues in the host.
        let catalog = try await second.discoverModels()
        let entry = try #require(catalog.matching("SECOND").first)
        #expect(entry.efforts == [.high])
        second.composerModelChoice = .init(upstream: entry.upstream, model: entry.id, effort: entry.efforts.first)
        second.draft = p.continue
        #expect(second.hostAvailability.host != nil)
        await second.requestFollowUp()?.value
        let continued = try #require(second.composerHostedRun)
        #expect(continued.conversationID == conversation)
        #expect(continued.answer == p.continueAnswer)
        try #require(continued.result?.outcome == "completed")
        #expect(second.turns.value?.map(\.prompt) == [p.start, p.continue])

        // A third run waits in the provider until the user stops it.
        second.composerModelChoice = .init() // Inherit the switched target.
        second.draft = p.cancel
        let stopping = try #require(second.requestFollowUp())
        #expect(await eventually { arrived(3) })
        #expect(await eventually { second.composerHostedRun?.canStop == true })
        let third = try #require(second.composerHostedRun)
        #expect(third.runID != runID && third.runID != continued.runID)
        await second.stopHostedRun(third.id).value
        await stopping.value
        #expect(second.hostedRun(third.id)?.result?.outcome == "cancelled")
        #expect(second.turns.value?.map(\.outcome) == ["completed", "completed", "cancelled"])
        #expect(try await bridge.activeRuns().isEmpty)
    }
}
