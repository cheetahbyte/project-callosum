import CallosumKit
import Foundation
import Observation

@MainActor @Observable
final class SidebarUsage {
    struct Route: Equatable, Sendable {
        let executable: URL
        let checkout: URL
        let hosted: Bool
    }

    private let now: @MainActor () -> Date
    private let sleepUntil: @MainActor (Date) async throws -> Void
    private let load: @MainActor (Route) async throws -> [ProviderUsage.Window]
    private var route: Route?
    private var windows: [ProviderUsage.Window] = []
    @ObservationIgnored private var polling: Task<Void, Never>?
    @ObservationIgnored private var expiry: Task<Void, Never>?

    init(
        now: @escaping @MainActor () -> Date = { Date() },
        sleepUntil: @escaping @MainActor (Date) async throws -> Void = { deadline in
            try await Task.sleep(for: .seconds(max(0, deadline.timeIntervalSinceNow)))
        },
        load: @escaping @MainActor (Route) async throws -> [ProviderUsage.Window] = { route in
            try await ProviderUsage.load(executable: route.executable, checkout: route.checkout, hosted: route.hosted)
        }
    ) {
        self.now = now
        self.sleepUntil = sleepUntil
        self.load = load
    }

    func rows(for requestedRoute: Route?) -> [SidebarUsageRow] {
        // The view can render a changed route before its lifecycle callback runs.
        guard let requestedRoute, requestedRoute == route else { return [] }
        return SidebarUsageRow.project(windows, now: now())
    }

    @discardableResult
    func setRoute(_ next: Route?) -> Task<Void, Never>? {
        guard route != next else { return polling }
        polling?.cancel()
        polling = nil
        replaceWindows([])
        route = next
        guard let next else { return nil }
        let task = Task { [weak self, now, sleepUntil, load] in
            while !Task.isCancelled, self != nil {
                let windows = (try? await load(next)) ?? []
                // The old load may finish despite cancellation, even on a return to the same route.
                guard !Task.isCancelled, self?.route == next else { return }
                self?.replaceWindows(windows)
                try? await sleepUntil(now().addingTimeInterval(300))
            }
        }
        polling = task
        return task
    }

    private func replaceWindows(_ incoming: [ProviderUsage.Window]) {
        expiry?.cancel()
        let time = now()
        windows = incoming.filter { $0.expiresAt > time }
        guard let firstDeadline = windows.map(\.expiresAt).min() else {
            expiry = nil
            return
        }
        // Expiry must not wait on a pending refresh.
        expiry = Task { [weak self, sleepUntil] in
            var deadline = firstDeadline
            while !Task.isCancelled {
                do { try await sleepUntil(deadline) } catch { return }
                guard !Task.isCancelled, let next = self?.expireWindows() else { return }
                deadline = next
            }
        }
    }

    private func expireWindows() -> Date? {
        let time = now()
        windows.removeAll { $0.expiresAt <= time }
        return windows.map(\.expiresAt).min()
    }
}

struct SidebarUsageRow: Identifiable {
    let id: String
    let selected: ProviderUsage.Window
    private let others: [ProviderUsage.Window]

    var label: String {
        switch id {
        case "codex": "Codex"
        case "claude-code": "Claude"
        default: Self.readable(id)
        }
    }

    enum Mark { case claudeSpark, openAIBlossom, generic }

    var mark: Mark {
        switch id {
        case "claude-code": .claudeSpark
        case "codex": .openAIBlossom
        default: .generic
        }
    }

    var percent: String { Self.percent(selected.usedPercent) }
    var isWarning: Bool { selected.usedPercent >= 75 }

    /// The tooltip and accessibility value describe exactly the same windows.
    var detail: String {
        (["Selected: \(Self.describe(selected))"] + others.map(Self.describe)).joined(separator: "\n")
    }

    static func project(_ windows: [ProviderUsage.Window], now: Date) -> [Self] {
        Dictionary(grouping: windows.filter { $0.expiresAt > now }, by: \.api)
            .compactMap { api, group in
                let ordered = group.sorted {
                    $0.usedPercent == $1.usedPercent ? $0.name < $1.name : $0.usedPercent > $1.usedPercent
                }
                guard let selected = ordered.first else { return nil }
                return Self(id: api, selected: selected, others: Array(ordered.dropFirst()))
            }
            .sorted { $0.id < $1.id }
    }

    private static func readable(_ id: String) -> String {
        let words = id.split { $0 == "_" || $0 == "-" }.joined(separator: " ")
        return words.isEmpty ? id : words.capitalized
    }

    private static func describe(_ window: ProviderUsage.Window) -> String {
        "\(readable(window.name)) (\(duration(window.windowMinutes))): \(percent(window.usedPercent))"
    }

    private static func percent(_ value: Double) -> String {
        value.formatted(.percent.scale(1).precision(.fractionLength(0...2)))
    }

    private static func duration(_ minutes: Int) -> String {
        if minutes.isMultiple(of: 1440) {
            let days = minutes / 1440
            return days == 1 ? "1 day" : "\(days) days"
        }
        if minutes.isMultiple(of: 60) {
            let hours = minutes / 60
            return hours == 1 ? "1 hour" : "\(hours) hours"
        }
        return minutes == 1 ? "1 minute" : "\(minutes) minutes"
    }
}

private extension ProviderUsage.Window {
    var expiresAt: Date {
        Date(timeIntervalSince1970: min(TimeInterval(observedAt) + 900, TimeInterval(resetsAt)))
    }
}
