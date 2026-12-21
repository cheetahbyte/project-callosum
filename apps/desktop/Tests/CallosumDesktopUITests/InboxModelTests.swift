import CallosumDesktopUI
import CallosumKit
import Foundation
import Testing

@Suite @MainActor struct InboxModelTests {
    @Test func refreshReadsOnlyThisCheckoutAndSurfacesFailureWithoutLeavingTheComposer() async throws {
        let h = try Harness()
        defer { h.remove() }
        await h.selectSource()
        #expect(h.model.inbox == .idle)
        await h.model.newConversation().value
        h.model.draft = "keep this"

        await h.model.reloadInbox().value
        #expect(h.model.inbox.value?.first?.id == "trigger-a")
        try h.fixture.write("", to: "fail-inbox")
        await h.model.reloadInbox().value
        guard case .failed(let reason) = h.model.inbox else { Issue.record("Expected inbox read failure"); return }
        #expect(reason.contains("inbox read refused"))
        #expect(h.model.detail == .newConversation)
        #expect(h.model.draft == "keep this")

        await h.model.selectCheckout(h.other).value
        await h.model.reloadInbox().value
        #expect(h.model.inbox == .loaded([]))
    }

    @Test func openingTheInspectorReadsAndRefreshesTheInboxOnlyWhileVisible() async throws {
        let h = try Harness()
        defer { h.remove() }
        await h.selectSource()
        h.model.inspectorTab = .inbox
        #expect(!h.hasFile("reading-inbox"))
        h.model.isInspectorShown = true
        try await h.waitFor("reading-inbox")
        await h.model.refresh().value
        #expect(h.model.inbox.value?.first?.id == "trigger-a")
        await h.model.selectCheckout(h.other).value
        #expect(h.model.inbox == .loaded([]))
        h.model.inspectorTab = .activity
        #expect(h.model.inbox == .idle)
    }

    @Test func obsoleteInboxReadsDoNotReplaceTheNewCheckoutInbox() async throws {
        let h = try Harness()
        defer { h.remove() }
        await h.selectSource()
        try h.fixture.write("", to: "hold-inbox")
        let previous = h.model.reloadInbox()
        try await h.waitFor("reading-inbox")

        await h.model.selectCheckout(h.other).value
        #expect(h.model.inbox == .idle)
        await h.model.reloadInbox().value
        try h.release("hold-inbox")
        await previous.value
        #expect(h.model.inbox == .loaded([]))
        #expect(h.model.selectedCheckout?.path == h.other.path)
    }

    @Test func opensTheExactSavedConversationWithoutChangingAnyDraft() async throws {
        let h = try Harness()
        defer { h.remove() }
        await h.selectSource()
        await h.model.openConversation("saved").value
        h.model.draft = "saved draft"
        await h.model.newConversation().value
        h.model.draft = "new draft"
        await h.model.reloadInbox().value

        let item = try #require(h.model.inbox.value?.first)
        await h.model.openInboxResult(item).value
        #expect(h.model.detail == .conversation("saved"))
        #expect(h.model.selectedCheckout?.path == h.source.path)
        #expect(h.model.turns.value?.map(\.runID) == ["run-check"])
        #expect(h.model.draft == "saved draft")
        #expect(h.model.inboxResultError == nil)
        await h.model.newConversation().value
        #expect(h.model.draft == "new draft")
        #expect(!h.hasFile("unexpected"))
    }

    @Test func aFreshModelFindsTheSameSavedRunUsingOnlyReads() async throws {
        let h = try Harness()
        defer { h.remove() }
        await h.selectSource()
        await h.model.reloadInbox().value
        let original = try #require(h.model.inbox.value?.first)

        let fresh = h.freshModel()
        await fresh.selectProject(h.source.path).value
        await fresh.selectCheckout(h.source).value
        await fresh.reloadInbox().value
        let rediscovered = try #require(fresh.inbox.value?.first)
        #expect(rediscovered == original)
        await fresh.openInboxResult(rediscovered).value
        #expect(fresh.detail == .conversation("saved"))
        #expect(fresh.turns.value?.map(\.runID) == ["run-check"])
        #expect(!h.hasFile("unexpected"))
    }

    @Test func anUnacceptedRowCannotOpenAConversation() async throws {
        let h = try Harness()
        defer { h.remove() }
        await h.selectSource()
        await h.model.reloadInbox().value
        let item = try #require(h.model.inbox.value?.last)

        #expect(h.model.inboxResultUnavailable(item) == "No run was accepted.")
        await h.model.openInboxResult(item).value
        #expect(h.model.detail == nil)
        #expect(!h.hasFile("reading-result"))
        #expect(!h.hasFile("unexpected"))
    }

    @Test(arguments: ["missing", "wrong-run", "wrong-conversation"])
    func unavailableSavedResultDoesNotLeaveTheCurrentComposer(mode: String) async throws {
        let h = try Harness()
        defer { h.remove() }
        await h.selectSource()
        await h.model.newConversation().value
        h.model.draft = "pending follow-up"
        await h.model.reloadInbox().value
        let item = try #require(h.model.inbox.value?.first)
        try h.fixture.write(mode, to: "result-mode")

        await h.model.openInboxResult(item).value
        #expect(h.model.detail == .newConversation)
        #expect(h.model.draft == "pending follow-up")
        let error = try #require(h.model.inboxResultError)
        #expect(error.contains(mode == "missing" ? "conversation not found" : "does not match"))
    }

    @Test func switchingCheckoutsInvalidatesBothAnOpeningResultAndItsOldRow() async throws {
        let h = try Harness()
        defer { h.remove() }
        await h.selectSource()
        await h.model.reloadInbox().value
        let item = try #require(h.model.inbox.value?.first)
        try h.fixture.write("", to: "hold-result")
        let opening = h.model.openInboxResult(item)
        try await h.waitFor("reading-result")

        await h.model.selectCheckout(h.other, detail: .newConversation).value
        h.model.draft = "other checkout draft"
        await h.model.reloadInbox().value
        #expect(h.model.inboxResultUnavailable(item) != nil)
        await h.model.openInboxResult(item).value
        try h.release("hold-result")
        await opening.value
        #expect(h.model.selectedCheckout?.path == h.other.path)
        #expect(h.model.detail == .newConversation)
        #expect(h.model.draft == "other checkout draft")
        #expect(!h.hasFile("unexpected"))
    }

    @Test func showsAndHidesASavedDecisionOnlyOnDemandWithoutLeavingTheComposer() async throws {
        let h = try Harness()
        defer { h.remove() }
        await h.selectSource()
        await h.model.newConversation().value
        h.model.draft = "keep my draft"
        await h.model.reloadInbox().value
        let item = try #require(h.model.inbox.value?.first)
        #expect(h.model.inboxDecision(for: item) == .idle)
        #expect(!h.hasFile("reading-decision"))

        let read = h.model.showInboxDecision(item)
        #expect(h.model.inboxDecision(for: item) == .loading)
        await read.value
        guard case .loaded(let brief?) = h.model.inboxDecision(for: item) else {
            Issue.record("Expected the saved brief")
            return
        }
        #expect(brief.recommendation == "Keep the guard")
        #expect(h.model.detail == .newConversation)
        #expect(h.model.draft == "keep my draft")
        h.model.hideInboxDecision()
        #expect(h.model.inboxDecision(for: item) == .idle)
        #expect(!h.hasFile("reading-result"))
        #expect(!h.hasFile("unexpected"))
    }

    @Test(arguments: ["refresh", "checkout", "hide", "cancel"])
    func abandoningAnInFlightDecisionDiscardsItWithoutChangingDrafts(action: String) async throws {
        let h = try Harness()
        defer { h.remove() }
        await h.selectSource()
        await h.model.newConversation().value
        h.model.draft = "original draft"
        await h.model.reloadInbox().value
        let item = try #require(h.model.inbox.value?.first)
        try h.fixture.write("", to: "hold-decision")
        let read = h.model.showInboxDecision(item)
        try await h.waitFor("reading-decision")

        switch action {
        case "refresh": await h.model.reloadInbox().value
        case "checkout":
            await h.model.selectCheckout(h.other, detail: .newConversation).value
            h.model.draft = "other draft"
            await h.model.reloadInbox().value
            await h.model.showInboxDecision(item).value
        case "hide": h.model.hideInboxDecision()
        default: read.cancel()
        }
        try h.release("hold-decision")
        await read.value
        #expect(h.model.inboxDecision(for: item) == .idle)
        #expect(h.model.detail == .newConversation)
        #expect(h.model.draft == (action == "checkout" ? "other draft" : "original draft"))
        if action == "checkout" {
            #expect(h.model.selectedCheckout == h.other)
            await h.model.selectCheckout(h.source, detail: .newConversation).value
            #expect(h.model.draft == "original draft")
        }
        #expect(!h.hasFile("unexpected"))
    }

    @Test func cancellingTheCurrentInboxRefreshLeavesAUsableInboxWithTheBriefClosed() async throws {
        let h = try Harness()
        defer { h.remove() }
        await h.selectSource()
        await h.model.newConversation().value
        h.model.draft = "keep my draft"
        await h.model.reloadInbox().value
        let item = try #require(h.model.inbox.value?.first)
        try h.release("reading-inbox")
        await h.model.showInboxDecision(item).value

        try h.fixture.write("", to: "hold-inbox")
        let refresh = h.model.reloadInbox()
        try await h.waitFor("reading-inbox")
        refresh.cancel()
        try h.release("hold-inbox")
        await refresh.value
        #expect(h.model.inbox.value?.first == item)
        #expect(h.model.inboxDecision(for: item) == .idle)
        #expect(h.model.detail == .newConversation)
        #expect(h.model.draft == "keep my draft")
    }

    @Test func anUnavailableDecisionDoesNotInterfereWithOpeningItsConversation() async throws {
        let h = try Harness()
        defer { h.remove() }
        await h.selectSource()
        await h.model.newConversation().value
        h.model.draft = "keep my draft"
        await h.model.reloadInbox().value
        let item = try #require(h.model.inbox.value?.first)
        let unaccepted = try #require(h.model.inbox.value?.last)
        await h.model.showInboxDecision(unaccepted).value
        #expect(h.model.inboxDecision(for: unaccepted) == .idle)
        #expect(!h.hasFile("reading-decision"))

        try h.fixture.write("", to: "decision-unavailable")
        await h.model.showInboxDecision(item).value
        #expect(h.model.inboxDecision(for: item) == .loaded(nil))
        #expect(h.model.detail == .newConversation)
        #expect(h.model.draft == "keep my draft")
        await h.model.openInboxResult(item).value
        #expect(h.model.turns.value?.map(\.runID) == ["run-check"])
        await h.model.newConversation().value
        #expect(h.model.draft == "keep my draft")
    }

    @MainActor private struct Harness {
        let fixture: Fixture
        let model: AppModel
        let defaults: UserDefaults
        let suite: String
        let git: URL
        let tool: URL
        let source: Checkout
        let other: Checkout

        init() throws {
            let fixture = try Fixture()
            self.fixture = fixture
            source = Checkout(path: fixture.checkout.path)
            let second = fixture.root.appendingPathComponent("other")
            try FileManager.default.createDirectory(at: second, withIntermediateDirectories: false)
            other = Checkout(path: second.path)
            git = try fixture.script("git", #"""
                printf 'worktree %s\nHEAD abc\nbranch refs/heads/main\n\nworktree %s\nHEAD def\ndetached\n\n' '\#(fixture.checkout.path)' '\#(second.path)'
                """#)
            tool = try fixture.script("callosum", #"""
                root='\#(fixture.root.path)'
                pause() {
                  : > "$root/reading-$1"
                  n=0
                  while [ -f "$root/hold-$1" ] && [ "$n" -lt 250 ]; do
                    sleep 0.02
                    n=$((n + 1))
                  done
                }
                case "$*" in
                'read inbox')
                  if [ "$(pwd -P)" = '\#(second.path)' ]; then
                    echo '{"version":1,"items":[]}'
                    exit 0
                  fi
                  [ "$(pwd -P)" = '\#(fixture.checkout.path)' ] || exit 2
                  pause inbox
                  if [ -f "$root/fail-inbox" ]; then echo 'inbox read refused' >&2; exit 1; fi
                  echo '{"version":1,"items":[{"assistant_id":"a1","assistant_name":"tests","responsibility_id":"r1","trigger_id":"trigger-a","triggered":"2026-12-20T12:00:00Z","run_id":"run-check","conversation_id":"saved","outcome":"completed","live":false},{"assistant_id":"a2","assistant_name":"builds","responsibility_id":"r2","trigger_id":"trigger-b","triggered":"2026-12-19T12:00:00Z","run_id":"","conversation_id":"","outcome":"not_accepted","live":false}]}' ;;
                'read decision run-check')
                  [ "$(pwd -P)" = '\#(fixture.checkout.path)' ] || { : > "$root/unexpected"; exit 2; }
                  pause decision
                  if [ -f "$root/decision-unavailable" ]; then
                    echo '{"version":1,"run_id":"run-check","conversation_id":"saved","available":false,"finding":"","evidence":"","recommendation":"","alternative":""}'
                    exit 0
                  fi
                  echo '{"version":1,"run_id":"run-check","conversation_id":"saved","available":true,"finding":"No regression","evidence":"Test suite passed","recommendation":"Keep the guard","alternative":"Revert the change"}' ;;
                'read conversation saved')
                  [ "$(pwd -P)" = '\#(fixture.checkout.path)' ] || { : > "$root/unexpected"; exit 2; }
                  pause result
                  mode=$(cat "$root/result-mode" 2>/dev/null)
                  if [ "$mode" = missing ]; then echo 'conversation not found' >&2; exit 1; fi
                  id=saved; run=run-check
                  [ "$mode" = wrong-conversation ] && id=saved-longer
                  [ "$mode" = wrong-run ] && run=unrelated
                  printf '{"version":1,"id":"%s","turns":[{"run_id":"%s","prompt":"Check the tests","steering":[],"outcome":"completed","answer":"Saved result"}]}\n' "$id" "$run" ;;
                'read conversations') echo '{"version":1,"conversations":[{"id":"unrelated","state":"completed","updated":"2026-12-21T12:00:00Z"}]}' ;;
                'read threads')
                  [ "$(pwd -P)" = '\#(fixture.checkout.path)' ] || { : > "$root/unexpected"; exit 2; }
                  echo '{"version":1,"threads":[{"id":"unrelated","workspace":"\#(fixture.checkout.path)","title":"Unrelated work","state":"completed","updated":"2026-12-21T12:00:00Z"}]}' ;;
                'read timeline') echo '{"version":1,"runs":[],"truncated":false}' ;;
                'host bridge') echo '{"version":1,"error":{"code":"unavailable","message":"No host serves this checkout."}}'; exit 1 ;;
                *) printf '%s\n' "$*" >> "$root/unexpected"; exit 2 ;;
                esac
                """#)
            suite = "inbox-\(UUID().uuidString)"
            defaults = try #require(UserDefaults(suiteName: suite))
            model = AppModel(defaults: defaults, environment: ["PATH": "", "CALLOSUM_BIN": tool.path], git: git)
        }

        func freshModel() -> AppModel {
            AppModel(defaults: defaults, environment: ["PATH": "", "CALLOSUM_BIN": tool.path], git: git)
        }

        func selectSource() async {
            await model.addProject(fixture.checkout).value
            await model.selectCheckout(source).value
        }

        func hasFile(_ name: String) -> Bool {
            FileManager.default.fileExists(atPath: fixture.root.appendingPathComponent(name).path)
        }

        func waitFor(_ name: String) async throws {
            for _ in 0..<250 {
                if hasFile(name) { return }
                try await Task.sleep(for: .milliseconds(20))
            }
            Issue.record("Timed out waiting for \(name)")
            throw CancellationError()
        }

        func release(_ name: String) throws {
            try FileManager.default.removeItem(at: fixture.root.appendingPathComponent(name))
        }

        func remove() {
            defaults.removePersistentDomain(forName: suite)
            fixture.remove()
        }
    }
}
