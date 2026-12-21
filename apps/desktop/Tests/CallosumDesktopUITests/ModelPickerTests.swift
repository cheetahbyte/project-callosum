@testable import CallosumDesktopUI
import CallosumKit
import Testing

@Suite struct ModelPickerTests {
    private func catalog(includeEast: Bool = true) async throws -> ModelCatalog {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let east = includeEast ? #",{"upstream":"East","id":"Text","efforts":["low"]}"# : ""
        let executable = try fixture.script("callosum", """
            cat <<'JSON'
            {"version":1,"upstreams":["West","East"],"models":[
                {"upstream":"West","id":"Text","efforts":["high"]},
                {"upstream":"West","id":"Code","efforts":[]}\(east)],"failures":[]}
            JSON
            """)
        return try await ModelCatalog.load(executable: executable, checkout: fixture.checkout, hosted: false)
    }

    @Test func navigationAndFilteringDoNotCommitOrSelectStaleRows() async throws {
        let result = try await catalog()
        let original = TurnModelChoice(upstream: "West", model: "Code")
        var draft = ModelPickerState(choice: original)
        draft.replaceCatalog(result)
        #expect(draft.cursor == result.models[1])
        draft.query = "text"
        draft.move(-1)
        #expect(draft.cursor == result.models[0])
        draft.move(1)
        draft.move(1)
        let east = try #require(draft.cursor)
        #expect(east.upstream == "East")
        #expect(draft.choice == original)
        draft.query = "missing"
        #expect(draft.cursor == nil)
        draft.choose(east)
        #expect(draft.choice == original)
        draft.query = "east"
        draft.choose(try #require(draft.cursor))
        #expect(draft.choice == TurnModelChoice(upstream: "East", model: "Text"))
        draft.reset()
        #expect(draft.choice == .init())
        #expect(draft.selected == nil)
        #expect(draft.matches == result.models)
    }

    @Test func switchingUpstreamsRequiresResolvingUnsupportedEffort() async throws {
        let result = try await catalog()
        var draft = ModelPickerState(choice: .init(upstream: "West", model: "Text", effort: .high))
        draft.replaceCatalog(result)
        #expect(draft.canApply)
        draft.choose(result.models[2])
        #expect(draft.effort == .high)
        #expect(draft.incompatible)
        #expect(!draft.canApply)
        draft.effort = .low
        #expect(draft.canApply)
        draft.choose(result.models[1])
        #expect(!draft.canApply)
        draft.effort = .default
        #expect(draft.canApply)
        #expect(draft.choice.effort == .default)
        draft.effort = nil
        #expect(draft.canApply)
        #expect(draft.choice.effort == nil)
    }

    @Test func refreshInvalidatesRowsWithoutLosingDraftOrSearch() async throws {
        let full = try await catalog()
        let partial = try await catalog(includeEast: false)
        var draft = ModelPickerState(choice: .init())
        draft.query = "east"
        draft.replaceCatalog(full)
        let east = try #require(draft.cursor)
        draft.choose(east)
        draft.replaceCatalog(nil)
        #expect(draft.cursor == nil)
        #expect(draft.groups.isEmpty)
        #expect(!draft.canApply)
        draft.replaceCatalog(partial)
        #expect(draft.unavailable)
        #expect(!draft.canApply)
        draft.replaceCatalog(full)
        #expect(draft.canApply)
        #expect(draft.selected == east)
        #expect(draft.matches == [east])

        var reopened = ModelPickerState(choice: draft.choice)
        reopened.replaceCatalog(partial)
        #expect(reopened.canApply)
        #expect(reopened.choice == draft.choice)
    }
}
