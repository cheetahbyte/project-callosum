import CallosumDesktopUI
import CallosumKit
import Foundation
import Testing

/// Switching between conversations, files and runs without losing work.
@MainActor
@Suite struct WorkflowTests {
    /// Three saved conversations, listed out of time order; every follow-up
    /// is refused after `delay` seconds, before a run is accepted.
    private static func callosum(_ fixture: Fixture, delay: String = "0") throws -> URL {
        try fixture.script("callosum", #"""
            case "$1:$2" in
              read:conversations)
                echo '{"version":1,"conversations":[{"id":"conv-a","state":"completed","updated":"2026-12-20T12:00:00Z"},{"id":"conv-b","state":"failed","updated":"2026-12-20T11:00:00Z"},{"id":"conv-c","state":"completed","updated":"2026-12-20T13:00:00Z"},{"id":"delegated","state":"completed","updated":"2026-12-20T14:00:00Z"}]}' ;;
              read:threads)
                printf '%s\n' '{"version":1,"threads":[
                  {"id":"conv-c","workspace":"\\#(fixture.root.path)/other","title":"Linked work","state":"completed","updated":"2026-12-20T13:00:00Z"},
                  {"id":"conv-a","workspace":"\\#(fixture.checkout.path)","title":"Main work","state":"completed","updated":"2026-12-20T12:00:00Z"},
                  {"id":"conv-b","workspace":"\\#(fixture.checkout.path)","title":"Earlier work","state":"failed","updated":"2026-12-20T11:00:00Z"}
                ]}' ;;
              read:conversation)
                printf '{"version":1,"id":"%s","turns":[{"run_id":"run-%s","prompt":"  Prompt of %s\\nsecond line","steering":[],"outcome":"completed","answer":"%s"}]}\n' "$3" "$3" "$3" "$(pwd -P)" ;;
              read:changes)
                echo '{"version":1,"changes":[]}' ;;
              read:run)
                echo 'no such run' >&2; exit 1 ;;
              host:bridge)
                req=$(cat)
                case "$req" in
                  *'"op":"status"'*) echo '{"version":1,"host":{"instance_id":"workflow","pid":1,"durable":true,"workspace":"/w"}}' ;;
                  *'"op":"list"'*) echo '{"version":1,"runs":[]}' ;;
                  *'"op":"start"'*) sleep \#(delay); echo '{"version":1,"error":{"code":"invalid_request","message":"set SOMA_URL before running inference"}}'; exit 1 ;;
                  *) exit 2 ;;
                esac ;;
              *) exit 2 ;;
            esac
            """#)
    }

    private static func model(_ fixture: Fixture, _ tool: URL, review: URL? = nil) -> AppModel {
        var environment = ["PATH": "", "CALLOSUM_BIN": tool.path]
        environment["CALLOSUM_REVIEW_BIN"] = review?.path
        let defaults = UserDefaults(suiteName: "callosum-workflow-\(UUID().uuidString)")!
        return AppModel(defaults: defaults, environment: environment, git: fixture.root.appendingPathComponent("git"))
    }

    @Test func eachComposerKeepsItsOwnDraftAcrossConversationsAndCheckouts() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let other = fixture.root.appendingPathComponent("other")
        try FileManager.default.createDirectory(at: other, withIntermediateDirectories: true)
        let model = Self.model(fixture, try Self.callosum(fixture))
        let checkout = Checkout(path: fixture.checkout.path)

        await model.selectCheckout(checkout, detail: .conversation("conv-a")).value
        model.draft = "for a"
        await model.openConversation("conv-b").value
        #expect(model.draft.isEmpty)
        model.draft = "for b"
        await model.newConversation().value
        #expect(model.draft.isEmpty)
        model.draft = "a new one"
        #expect(model.hasDraft("conv-a") && model.hasDraft("conv-b") && model.hasDraft(nil))
        #expect(!model.hasDraft("conv-c"))

        await model.openConversation("conv-a").value
        #expect(model.turns.value?.first?.answer == fixture.checkout.path)
        let switchCheckout = model.selectCheckout(Checkout(path: other.path), detail: .conversation("conv-a"))
        #expect(model.turns == .loading, "the previous checkout’s transcript must not remain visible")
        await switchCheckout.value
        #expect(model.turns.value?.first?.answer == other.path)
        #expect(model.draft.isEmpty, "the same ID in another checkout is another composer")
        #expect(!model.hasDraft(nil))

        await model.selectCheckout(checkout, detail: .conversation("conv-a")).value
        #expect(model.draft == "for a")
        await model.openConversation("conv-b").value
        #expect(model.draft == "for b")
        await model.newConversation().value
        #expect(model.draft == "a new one")

        model.draft = ""
        #expect(!model.hasDraft(nil), "an emptied composer has no draft")
    }

    @Test func aChangedFileOrRunReturnsToTheConversationWithItsDraft() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let review = try fixture.script("callosum-review", """
            echo '{"root":"/r","head":"abc","branch":"main","files":[{"path":"a.txt","status":"modified","diff":"+x","truncated":false}]}'
            """)
        let model = Self.model(fixture, try Self.callosum(fixture), review: review)
        let checkout = Checkout(path: fixture.checkout.path)

        await model.selectCheckout(checkout, detail: .conversation("conv-a")).value
        #expect(!model.canReturnToConversation, "already in the conversation")
        model.draft = "half written"

        await model.selectDetail(.file("a.txt")).value
        #expect(model.selectedFile?.path == "a.txt")
        #expect(model.draft.isEmpty, "a file has no composer")
        #expect(model.canReturnToConversation)
        await model.openRun("run-x").value
        #expect(model.detail == .run("run-x"))
        #expect(model.canReturnToConversation, "still the conversation the file was opened from")

        await model.returnToConversation().value
        #expect(model.detail == .conversation("conv-a"))
        #expect(model.draft == "half written")
        #expect(model.turns.value?.map(\.runID) == ["run-conv-a"])
        #expect(!model.canReturnToConversation)

        await model.newConversation().value
        await model.selectDetail(.file("a.txt")).value
        await model.returnToConversation().value
        #expect(model.detail == .newConversation, "returns to a new conversation too")

        await model.selectCheckout(Checkout(path: fixture.root.path), detail: .file("a.txt")).value
        #expect(!model.canReturnToConversation, "a checkout change forgets where to return")
        #expect(model.returnDetail == nil)
    }

    @Test func nextAndPreviousConversationFollowTheNewestFirstOrderAndStopAtTheEnds() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let linked = fixture.root.appendingPathComponent("other")
        try FileManager.default.createDirectory(at: linked, withIntermediateDirectories: true)
        try fixture.script("git", """
            printf 'worktree %s\\n\\nworktree %s\\n' '\(fixture.checkout.path)' '\(linked.path)'
            """)
        let model = Self.model(fixture, try Self.callosum(fixture))
        await model.addProject(fixture.checkout).value
        #expect(model.recentGroups.flatMap(\.conversations).map(\.id) == ["delegated", "conv-c", "conv-a", "conv-b"])
        #expect(model.projectThreads.value?.map(\.id) == ["conv-c", "conv-a", "conv-b"])
        #expect(model.projectThreads.value?.map(\.title) == ["Linked work", "Main work", "Earlier work"])
        #expect(model.title(of: "conv-c") == "Linked work")
        #expect(model.turns == .idle, "titles are available without opening a conversation")
        model.draft = "new draft in main"

        await model.openAdjacentConversation(1).value
        #expect(model.detail == .conversation("conv-c"), "without an open conversation: the newest")
        #expect(model.selectedCheckout?.path == linked.path)
        #expect(model.turns.value?.map(\.runID) == ["run-conv-c"])
        #expect(model.turns.value?.first?.answer == linked.path)
        #expect(model.draft.isEmpty)
        model.draft = "linked draft"
        await model.openAdjacentConversation(1).value
        #expect(model.detail == .conversation("conv-a"))
        #expect(model.selectedCheckout?.path == fixture.checkout.path)
        #expect(model.draft.isEmpty)
        #expect(model.turns.value?.map(\.runID) == ["run-conv-a"])
        await model.openAdjacentConversation(1).value
        await model.openAdjacentConversation(1).value
        #expect(model.detail == .conversation("conv-b"))
        await model.openAdjacentConversation(-1).value
        #expect(model.detail == .conversation("conv-a"))
        await model.openAdjacentConversation(-5).value
        #expect(model.detail == .conversation("conv-c"))
        #expect(model.selectedCheckout?.path == linked.path)
        #expect(model.draft == "linked draft")
        await model.selectCheckout(Checkout(path: fixture.checkout.path), detail: .newConversation).value
        #expect(model.draft == "new draft in main")
    }

    @Test func anOpenedConversationIsTitledByTheFirstLineOfItsFirstPrompt() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let model = Self.model(fixture, try Self.callosum(fixture))
        await model.selectCheckout(Checkout(path: fixture.checkout.path)).value
        #expect(model.title(of: "conv-a") == "conv-a", "unseen: the ID")

        await model.openConversation("conv-a").value
        #expect(model.title(of: "conv-a") == "Prompt of conv-a")
        #expect(model.title(of: "conv-b") == "conv-b")
    }

    @Test func aRefusedFollowUpReturnsItsTextToItsOwnComposerAfterTheUserMovedOn() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let model = Self.model(fixture, try Self.callosum(fixture, delay: "0.3"))
        await model.selectCheckout(Checkout(path: fixture.checkout.path), detail: .conversation("conv-a")).value

        model.draft = "please"
        let task = try #require(model.requestFollowUp())
        #expect(!model.hasDraft("conv-a"))
        await model.openConversation("conv-b").value
        model.draft = "unrelated"
        await task.value

        #expect(model.detail == .conversation("conv-b"))
        #expect(model.composerHostedRun == nil, "the unrelated chat must not show the refusal")
        #expect(model.draft == "unrelated")
        #expect(model.hasDraft("conv-a"))
        await model.openConversation("conv-a").value
        #expect(model.composerHostedRun?.phase == .refused(code: .invalidRequest, message: "set SOMA_URL before running inference"))
        #expect(model.draft == "please")
    }

    @Test func focusComposerReturnsFromReviewToTheComposerWithItsDraft() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let model = Self.model(fixture, try Self.callosum(fixture))
        let checkout = Checkout(path: fixture.checkout.path)

        await model.selectCheckout(checkout, detail: .conversation("conv-a")).value
        model.draft = "half written"
        await model.selectDetail(.file("a.txt")).value
        await model.openRun("run-x").value
        await model.focusComposer().value

        #expect(model.selectedCheckout == checkout)
        #expect(model.detail == .conversation("conv-a"))
        #expect(model.draft == "half written")
        #expect(model.wantsComposerFocus == true)
    }

    @Test func aPendingFocusRequestDoesNotFollowNavigationToAnotherComposer() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let model = Self.model(fixture, try Self.callosum(fixture))
        let checkout = Checkout(path: fixture.checkout.path)

        await model.selectCheckout(checkout).value
        await model.newConversation().value
        #expect(model.wantsComposerFocus == true)
        await model.openConversation("conv-a").value
        #expect(model.wantsComposerFocus == false)

        model.focusComposer()
        #expect(model.wantsComposerFocus == true)
        await model.selectCheckout(Checkout(path: fixture.root.path), detail: .conversation("conv-a")).value
        #expect(model.wantsComposerFocus == false, "the same conversation ID in a different checkout is another composer")
    }

    @Test func newConversationAndFocusComposerAskTheComposerForFocus() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let model = Self.model(fixture, try Self.callosum(fixture))
        model.focusComposer()
        #expect(!model.wantsComposerFocus, "no composer is shown")

        let checkout = Checkout(path: fixture.checkout.path)
        await model.selectCheckout(checkout, detail: .conversation("conv-a")).value
        model.draft = "unsent follow-up"
        await model.newConversation().value
        #expect(model.selectedCheckout == checkout)
        #expect(model.detail == .newConversation)
        #expect(model.draft.isEmpty)
        #expect(model.wantsComposerFocus)
        #expect(model.composerHostedRun == nil, "opening a composer does not send anything")
        model.draft = "unsent first message"
        model.wantsComposerFocus = false
        await model.openConversation("conv-a").value
        #expect(model.draft == "unsent follow-up")
        #expect(!model.wantsComposerFocus, "opening a conversation leaves focus where it is")
        model.focusComposer()
        #expect(model.wantsComposerFocus)
        await model.newConversation().value
        #expect(model.draft == "unsent first message")
    }
}

@Suite struct RecentGroupTests {
    private func summaries(_ entries: [(String, String)]) throws -> [ConversationSummary] {
        let items = entries.map { #"{"id":"\#($0.0)","state":"completed","updated":"\#($0.1)"}"# }
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .iso8601
        return try decoder.decode([ConversationSummary].self, from: Data("[\(items.joined(separator: ","))]".utf8))
    }

    @Test func conversationsAreGroupedByDayNewestFirstWithoutEmptyGroups() throws {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "UTC")!
        let now = try #require(ISO8601DateFormatter().date(from: "2026-12-20T09:00:00Z"))
        let list = try summaries([
            ("old", "2026-10-01T10:00:00Z"),
            ("yesterday-late", "2026-12-19T23:59:00Z"),
            ("today", "2026-12-20T00:10:00Z"),
            ("week", "2026-12-14T10:00:00Z"),
            ("future", "2026-12-21T10:00:00Z"),
            ("month", "2026-11-25T10:00:00Z"),
            ("yesterday-early", "2026-12-19T00:00:00Z"),
        ])

        let groups = RecentGroup.group(list, now: now, calendar: calendar)
        #expect(groups.map(\.title) == ["Today", "Yesterday", "Previous 7 Days", "Previous 30 Days", "Older"])
        #expect(groups.map { $0.conversations.map(\.id) } == [
            ["future", "today"], ["yesterday-late", "yesterday-early"], ["week"], ["month"], ["old"],
        ])
        #expect(RecentGroup.group(Array(list.prefix(1)), now: now, calendar: calendar).map(\.title) == ["Older"])
        #expect(RecentGroup.group([], now: now, calendar: calendar).isEmpty)
    }
}
