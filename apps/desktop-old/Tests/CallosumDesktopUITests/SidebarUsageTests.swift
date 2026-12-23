import CallosumKit
@testable import CallosumDesktopUI
import Foundation
import Testing

@MainActor @Suite struct SidebarUsageTests {
    @Test func showsFreshUsageAtLaunchAndDuringNavigationWithoutACheckout() async throws {
        let model = AppModel(defaults: try #require(UserDefaults(suiteName: UUID().uuidString)),
                             environment: ["CALLOSUM_BIN": "/usr/bin/true"])
        let clock = TestClock(), loader = GatedLoader()
        let usage = makeUsage(clock, loader)
        defer { usage.setRoute(nil); loader.drain() }

        #expect(model.callosum != nil)
        #expect(model.selectedProject == nil && model.selectedCheckout == nil && model.detail == nil)
        let launchRoute = try #require(model.sidebarUsageRoute, "The main sidebar needs a usage route before a checkout is selected.")
        usage.setRoute(launchRoute)
        try await wait { !loader.requests.isEmpty }
        loader.finish(0, .success([reading(74)]))
        try await wait { usage.rows(for: model.sidebarUsageRoute).first?.selected.usedPercent == 74 }

        let checkout = Checkout(path: "/")
        await model.selectCheckout(checkout, detail: .newConversation).value
        usage.setRoute(model.sidebarUsageRoute)
        #expect(usage.rows(for: model.sidebarUsageRoute).first?.selected.usedPercent == 74)
        await model.selectCheckout(nil).value
        usage.setRoute(model.sidebarUsageRoute)
        #expect(usage.rows(for: model.sidebarUsageRoute).first?.selected.usedPercent == 74)
    }

    @Test func selectedHostSuppliesUsageEvenWithoutAnOpenChat() async throws {
        let model = AppModel(defaults: try #require(UserDefaults(suiteName: UUID().uuidString)),
                             environment: ["CALLOSUM_BIN": "/usr/bin/true"])
        let clock = TestClock(), loader = GatedLoader()
        let usage = makeUsage(clock, loader)
        defer { usage.setRoute(nil); loader.drain() }

        let checkout = Checkout(path: "/")
        await model.selectCheckout(checkout).value
        let status = Data(#"{"instance_id":"fixture-host","pid":1,"durable":true,"workspace":"/"}"#.utf8)
        model.hosts[checkout.path] = .available(try JSONDecoder().decode(HostInfo.self, from: status))
        #expect(model.detail == nil)

        let hosted = try #require(model.sidebarUsageRoute)
        #expect(hosted.hosted && hosted.checkout == checkout.url)
        usage.setRoute(hosted)
        try await wait { !loader.requests.isEmpty }
        loader.finish(0, .success([reading(82)]))
        try await wait { usage.rows(for: model.sidebarUsageRoute).first?.selected.usedPercent == 82 }
    }

    @Test func identifiesKnownUsageProvidersByProductNameAndBrandMark() {
        let rows = SidebarUsageRow.project([
            reading(82, api: "claude-code"),
            reading(76, api: "codex"),
        ], now: TestClock().now)

        #expect(rows.map(\.label) == ["Claude", "Codex"])
        #expect(rows.map(\.mark) == [.claudeSpark, .openAIBlossom])
    }

    @Test func projectsOneRowPerAPIWithoutCombiningWindows() throws {
        let clock = TestClock()
        let rows = SidebarUsageRow.project([
            reading(74.99, api: "codex", name: "primary", minutes: 300),
            reading(74, api: "codex", name: "secondary", minutes: 10_080),
            reading(99, api: "codex", name: "expired", reset: 1000),
            reading(75, api: "claude-code", name: "weekly_sonnet", minutes: 10_080),
            reading(75, api: "claude-code", name: "weekly_opus", minutes: 10_080),
            reading(0, api: "new_provider"),
        ], now: clock.now)
        #expect(rows.map(\.id) == ["claude-code", "codex", "new_provider"])
        let claude = try #require(rows.first)
        #expect(claude.selected.name == "weekly_opus")
        #expect(claude.selected.usedPercent == 75 && claude.isWarning)
        // Localized percentage formatting may include a nonbreaking space before the sign.
        #expect(normalizedDetail(claude).contains("Selected: Weekly Opus (7 days): 75%"))
        #expect(normalizedDetail(claude).contains("Weekly Sonnet (7 days): 75%"))
        let codex = try #require(rows.dropFirst().first)
        #expect(codex.selected.name == "primary")
        #expect(codex.selected.usedPercent == 74.99 && !codex.isWarning)
        #expect(codex.detail.contains("Primary (5 hours)"))
        #expect(normalizedDetail(codex).contains("Secondary (7 days): 74%"))
        #expect(!codex.detail.contains("Expired"))
        let unknown = try #require(rows.last)
        #expect(unknown.label == "New Provider" && unknown.mark == .generic)
        #expect(unknown.selected.usedPercent == 0 && !unknown.isWarning)
        #expect(normalizedDetail(unknown).contains("0%"))
    }

    @Test(arguments: [false, true]) func refreshesWithoutOverlapAndHidesEmptyOrFailure(fails: Bool) async throws {
        let clock = TestClock(), loader = GatedLoader()
        let usage = makeUsage(clock, loader)
        defer { usage.setRoute(nil); loader.drain() }
        #expect(usage.rows(for: route()).isEmpty)
        usage.setRoute(route())
        try await wait { loader.requests.count == 1 }
        #expect(usage.rows(for: route()).isEmpty)
        loader.finish(0, .success([reading(74)]))
        try await wait { clock.isSleeping(until: 1300) }
        #expect(usage.rows(for: route()).first?.selected.usedPercent == 74)
        #expect(usage.rows(for: route()).first?.isWarning == false)
        usage.setRoute(route()) // a recomputation does not trigger a new fetch
        clock.advance(to: 1299)
        #expect(loader.requests.count == 1)
        clock.advance(to: 1300)
        try await wait { loader.requests.count == 2 }
        #expect(usage.rows(for: route()).first?.selected.usedPercent == 74)
        clock.advance(to: 1601)
        #expect(!clock.isSleeping(until: 1600))
        #expect(loader.requests.count == 2)
        loader.finish(1, fails ? .failure(ProviderUsage.LoadError.unavailable) : .success([]))
        try await wait { clock.isSleeping(until: 1901) }
        #expect(usage.rows(for: route()).isEmpty)
        #expect(loader.requests.count == 2)
    }

    @Test func expiresAtResetDuringAReadAndAtFifteenMinutes() async throws {
        let clock = TestClock(), loader = GatedLoader()
        let usage = makeUsage(clock, loader)
        defer { usage.setRoute(nil); loader.drain() }
        usage.setRoute(route())
        try await wait { loader.requests.count == 1 }
        let short = reading(80, name: "short", reset: 1400)
        let long = reading(74, name: "long", reset: 2500)
        loader.finish(0, .success([short, long]))
        try await wait { clock.isSleeping(until: 1300) && clock.isSleeping(until: 1400) }
        clock.advance(to: 1300)
        try await wait { loader.requests.count == 2 }
        #expect(usage.rows(for: route()).first?.selected.name == "short")
        clock.advance(to: 1400)
        try await wait { clock.isSleeping(until: 1900) }
        #expect(usage.rows(for: route()).first?.selected.name == "long")
        #expect(usage.rows(for: route()).first?.detail.contains("Short") == false)
        clock.advance(to: 1900)
        try await wait { usage.rows(for: route()).isEmpty }
        #expect(loader.requests.count == 2)
        loader.finish(1, .success([short, long]))
        try await wait { clock.isSleeping(until: 2200) }
        #expect(usage.rows(for: route()).isEmpty)
    }

    @Test func ignoresAnObsoleteReadAfterTheNewRoutePublishesAndCancelsOnDisappearance() async throws {
        let clock = TestClock(), loader = GatedLoader()
        let usage = makeUsage(clock, loader)
        defer { usage.setRoute(nil); loader.drain() }
        let local = route(), hosted = route(hosted: true)
        let obsolete = try #require(usage.setRoute(local))
        try await wait { loader.requests == [local] }
        usage.setRoute(hosted)
        #expect(obsolete.isCancelled)
        #expect(usage.rows(for: hosted).isEmpty)
        try await wait { loader.requests == [local, hosted] }
        loader.finish(1, .success([reading(75)]))
        try await wait { usage.rows(for: hosted).first?.selected.usedPercent == 75 }
        loader.finish(0, .success([reading(99)]))
        await obsolete.value
        #expect(usage.rows(for: hosted).first?.selected.usedPercent == 75)
        #expect(usage.rows(for: local).isEmpty)

        let moved = route(hosted: true, checkout: "/second")
        #expect(usage.rows(for: moved).isEmpty) // before the route-change callback
        let last = try #require(usage.setRoute(moved))
        try await wait { loader.requests == [local, hosted, moved] }
        usage.setRoute(nil)
        #expect(last.isCancelled)
        loader.finish(2, .success([reading(80)]))
        await last.value
        #expect(usage.rows(for: moved).isEmpty)
        #expect(route(executable: "/other-helper") != local)
    }

    private func normalizedDetail(_ row: SidebarUsageRow) -> String {
        row.detail.replacingOccurrences(of: #"\h+%"#, with: "%", options: .regularExpression)
    }

    private func makeUsage(_ clock: TestClock, _ loader: GatedLoader) -> SidebarUsage {
        SidebarUsage(now: { clock.now }, sleepUntil: { try await clock.sleep(until: $0) }, load: { try await loader.read($0) })
    }

    private func route(hosted: Bool = false, checkout: String = "/checkout", executable: String = "/helper") -> SidebarUsage.Route {
        .init(executable: URL(fileURLWithPath: executable), checkout: URL(fileURLWithPath: checkout), hosted: hosted)
    }

    private func reading(_ percent: Double, api: String = "codex", name: String = "primary",
                         minutes: Int = 300, reset: Int64 = 2500) -> ProviderUsage.Window {
        .init(api: api, name: name, usedPercent: percent, windowMinutes: minutes, observedAt: 1000, resetsAt: reset)
    }

    private func wait(until condition: () -> Bool) async throws {
        let deadline = ContinuousClock.now + .seconds(3)
        while !condition(), ContinuousClock.now < deadline { try await Task.sleep(for: .milliseconds(1)) }
        try #require(condition())
    }
}

@MainActor private final class TestClock {
    private(set) var now = Date(timeIntervalSince1970: 1000)
    private var sleepers: [UUID: (Date, AsyncStream<Void>.Continuation)] = [:]

    func sleep(until deadline: Date) async throws {
        if deadline <= now { return }
        let id = UUID()
        let (stream, continuation) = AsyncStream<Void>.makeStream()
        sleepers[id] = (deadline, continuation)
        defer { sleepers.removeValue(forKey: id) }
        for await _ in stream {}
        try Task.checkCancellation()
    }

    func isSleeping(until seconds: TimeInterval) -> Bool {
        sleepers.values.contains { $0.0.timeIntervalSince1970 == seconds }
    }

    func advance(to seconds: TimeInterval) {
        now = Date(timeIntervalSince1970: seconds)
        for (deadline, continuation) in sleepers.values where deadline <= now { continuation.finish() }
    }
}

@MainActor private final class GatedLoader {
    private(set) var requests: [SidebarUsage.Route] = []
    private var pending: [Int: CheckedContinuation<[ProviderUsage.Window], any Error>] = [:]

    func read(_ route: SidebarUsage.Route) async throws -> [ProviderUsage.Window] {
        try await withCheckedThrowingContinuation { continuation in
            pending[requests.count] = continuation
            requests.append(route)
        }
    }

    func finish(_ index: Int, _ result: Result<[ProviderUsage.Window], any Error>) {
        pending.removeValue(forKey: index)?.resume(with: result)
    }

    func drain() {
        for index in Array(pending.keys) { finish(index, .failure(CancellationError())) }
    }
}
