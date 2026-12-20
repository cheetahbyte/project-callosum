import CallosumDesktopUI
import CallosumKit
import Foundation
import Testing

/// What `scripts/desktop-parallel-e2e.py` prepared: the real command, a
/// temporary Git project without a host, and a loopback provider whose
/// request for prompt N marks `arrived-N` in `gates` and waits for
/// `release-N`. The test writes `checkouts.json` (the created checkouts'
/// paths); the script then serves a host in each and writes `served`.
/// Absent, the suite is skipped.
private struct Prepared: Decodable {
    let callosum, git, project, gates: String
    let prompts, answers: [String]

    static let file = ProcessInfo.processInfo.environment["CALLOSUM_DESKTOP_PARALLEL_E2E"]

    static func load() throws -> Prepared {
        try JSONDecoder().decode(Prepared.self, from: Data(contentsOf: URL(fileURLWithPath: try #require(file))))
    }

    func gate(_ name: String) -> URL { URL(fileURLWithPath: gates).appendingPathComponent(name) }

    func exists(_ name: String) -> Bool { FileManager.default.fileExists(atPath: gate(name).path) }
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

/// The app model against two real hosts, one in each of two checkouts it
/// created, through `callosum host bridge`.
@MainActor
@Suite(.enabled(if: Prepared.file != nil, "set by scripts/desktop-parallel-e2e.py"), .serialized)
struct ParallelHostedEndToEndTests {
    @Test func twoCreatedCheckoutsRunInTheirOwnHostsAndAreFoundAgain() async throws {
        let p = try Prepared.load()
        let suite = "callosum-desktop-parallel-e2e-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        var environment = ProcessInfo.processInfo.environment
        environment["CALLOSUM_BIN"] = p.callosum
        environment["PATH"] = ""
        func session() -> AppModel {
            AppModel(defaults: defaults, environment: environment, git: URL(fileURLWithPath: p.git))
        }

        // The app creates two checkouts of the main one; none has a host yet.
        var first: AppModel? = session()
        await first!.addProject(URL(fileURLWithPath: p.project, isDirectory: true)).value
        let main = try #require(first!.checkouts.value?.first { $0.path == p.project })
        var created: [Checkout] = []
        for _ in 0..<2 {
            await first!.selectCheckout(main).value
            #expect(first!.runMode == .local)
            await first!.createWorkspace()?.value
            let made = try #require(first!.workspaceCreation.value, "creation: \(first!.workspaceCreation)")
            #expect(made.source == p.project)
            let selected = try #require(first!.selectedCheckout)
            #expect(selected.path == made.path)
            #expect(first!.detail == .newConversation)
            created.append(selected)
        }
        let paths = created.map(\.path)
        #expect(Set(paths).count == 2)
        #expect(Set(first!.checkouts.value?.map(\.path) ?? []) == Set([p.project] + paths))

        // The script serves one host in each created checkout.
        try JSONEncoder().encode(paths).write(to: p.gate("checkouts.json"), options: .atomic)
        #expect(await eventually { p.exists("served") })

        // A start in each checkout runs in that checkout's host; both wait in
        // the provider at once.
        var runIDs: [String] = []
        var conversations: [String] = []
        for (index, checkout) in created.enumerated() {
            await first!.selectCheckout(checkout, detail: .newConversation).value
            #expect(first!.hostAvailability.host?.durable == true, "host of \(checkout.path)")
            #expect(first!.hostListFailure == nil)
            #expect(first!.runMode == .hosted)
            first!.draft = p.prompts[index]
            first!.requestFollowUp()
            #expect(first!.confirmation?.mode == .hosted)
            #expect(first!.confirmation?.checkout == checkout.path)
            #expect(first!.confirmFollowUp() != nil)
            #expect(await eventually { p.exists("arrived-\(index + 1)") })
            #expect(await eventually { first!.composerHostedRun?.connection == .following })
            let run = try #require(first!.composerHostedRun)
            #expect(run.checkout == checkout.path)
            runIDs.append(try #require(run.runID))
            conversations.append(try #require(run.conversationID))
        }
        #expect(p.exists("arrived-1") && p.exists("arrived-2"))
        #expect(Set(runIDs).count == 2)
        #expect(first!.hostedRuns.filter(\.isActive).count == 2)
        // The main checkout has no host: work there would run locally.
        await first!.selectCheckout(main).value
        #expect(first!.runMode == .local)

        // Quitting stops only the following; each host keeps its own run.
        first!.detachHostedRuns()
        first = nil
        let bridges = created.map { HostBridge(executable: URL(fileURLWithPath: p.callosum), checkout: $0.url) }
        #expect(try await bridges[0].activeRuns().map(\.runID) == [runIDs[0]])
        #expect(try await bridges[1].activeRuns().map(\.runID) == [runIDs[1]])

        // A new session finds each checkout's run again, and only that one.
        let second = session()
        await second.addProject(URL(fileURLWithPath: p.project, isDirectory: true)).value
        await second.selectCheckout(created[0], detail: .conversation(conversations[0])).value
        let found1 = try #require(second.composerHostedRun)
        #expect(found1.runID == runIDs[0])
        #expect(second.checkoutHostedRuns.map(\.runID) == [runIDs[0]])
        #expect(await eventually { second.hostedRun(found1.id)?.connection == .following })

        // Ending the first run leaves the second running in its own host.
        try Data().write(to: p.gate("release-1"))
        #expect(await eventually { second.hostedRun(found1.id)?.hasEnded == true })
        #expect(second.hostedRun(found1.id)?.answer == p.answers[0])
        #expect(second.hostedRun(found1.id)?.result?.outcome == "completed")
        #expect(await eventually { second.turns.value?.map(\.prompt) == [p.prompts[0]] })
        #expect(try await bridges[1].activeRuns().map(\.runID) == [runIDs[1]])

        await second.selectCheckout(created[1], detail: .conversation(conversations[1])).value
        let found2 = try #require(second.composerHostedRun)
        #expect(found2.runID == runIDs[1])
        #expect(second.checkoutHostedRuns.map(\.runID) == [runIDs[1]])
        #expect(await eventually { second.hostedRun(found2.id)?.connection == .following })
        try Data().write(to: p.gate("release-2"))
        #expect(await eventually { second.hostedRun(found2.id)?.hasEnded == true })
        #expect(second.hostedRun(found2.id)?.answer == p.answers[1])
        #expect(second.hostedRun(found2.id)?.result?.outcome == "completed")
        #expect(await eventually { second.conversations.value?.map(\.id) == [conversations[1]] })

        await second.selectCheckout(created[0]).value
        #expect(await eventually { second.conversations.value?.map(\.id) == [conversations[0]] })
        await second.selectCheckout(main).value
        #expect(await eventually { second.conversations == .loaded([]) })
        #expect(try await bridges[0].activeRuns().isEmpty)
        #expect(try await bridges[1].activeRuns().isEmpty)
    }
}
