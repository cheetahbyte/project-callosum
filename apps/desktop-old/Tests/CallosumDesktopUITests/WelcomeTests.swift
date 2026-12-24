@testable import CallosumDesktopUI
import CallosumKit
import Foundation
import Testing

/// The start page's recent conversations across projects.
@MainActor
@Suite struct WelcomeTests {
    /// Two projects: `checkout` lists "old" and "shared", `other` lists "new" and "shared".
    private func model(_ fixture: Fixture) throws -> (model: AppModel, other: URL) {
        let other = fixture.root.appendingPathComponent("other")
        try FileManager.default.createDirectory(at: other, withIntermediateDirectories: true)
        try fixture.script("git", #"printf 'worktree %s\n\n' "$(pwd -P)""#)
        let tool = try fixture.script("callosum", #"""
            thread() { printf '{"id":"%s","workspace":"%s","title":"%s","state":"completed","updated":"2026-12-%sT10:00:00Z"}' "$1" "$2" "$1" "$3"; }
            here=$(pwd -P)
            case "$1:$2" in
              read:threads)
                case "$here" in
                  */other) own=$(thread new "$here" 22) ;;
                  *) own=$(thread old "$here" 20) ;;
                esac
                printf '{"version":1,"threads":[%s,%s]}\n' "$own" "$(thread shared '\#(fixture.checkout.path)' 21)" ;;
              read:conversation) printf '{"version":1,"id":"%s","turns":[]}\n' "$3" ;;
              read:conversations) echo '{"version":1,"conversations":[]}' ;;
              *) exit 2 ;;
            esac
            """#)
        let defaults = UserDefaults(suiteName: "callosum-welcome-\(UUID().uuidString)")!
        defaults.set([fixture.checkout.path, other.path], forKey: AppModel.projectsKey)
        let model = AppModel(defaults: defaults, environment: ["PATH": "", "CALLOSUM_BIN": tool.path],
                             git: fixture.root.appendingPathComponent("git"))
        return (model, other)
    }

    private func loadRecents(_ model: AppModel) async throws {
        model.prefetchProjects()
        for _ in 0..<500 where model.recentThreads(limit: 5).count < 3 {
            try await Task.sleep(for: .milliseconds(10))
        }
    }

    @Test func recentConversationsSpanProjectsNewestFirstWithoutDuplicates() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let (model, _) = try model(fixture)
        #expect(model.recentThreads(limit: 5).isEmpty)

        try await loadRecents(model)

        #expect(model.recentThreads(limit: 5).map(\.id) == ["new", "shared", "old"])
        #expect(model.recentThreads(limit: 2).map(\.id) == ["new", "shared"])
        #expect(model.selectedProject == nil, "listing recent work must not open a project")
    }

    @Test func openingARecentConversationSelectsItsProject() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let (model, other) = try model(fixture)
        try await loadRecents(model)
        let recent = try #require(model.recentThreads(limit: 1).first)

        await model.openRecentThread(recent).value

        #expect(model.selectedProject == other.path)
        #expect(model.selectedCheckout?.path == other.path)
        #expect(model.detail == .conversation("new"))
        #expect(model.turns == .loaded([]))
    }

    @Test(arguments: [(4, "Good evening"), (5, "Good morning"), (12, "Good afternoon"), (18, "Good evening")])
    func greetingFollowsTheClock(hour: Int, greeting: String) throws {
        let calendar = Calendar(identifier: .gregorian)
        let date = try #require(calendar.date(from: DateComponents(year: 2026, month: 12, day: 22, hour: hour)))
        #expect(WelcomeView.greeting(at: date, calendar: calendar) == greeting)
    }
}
