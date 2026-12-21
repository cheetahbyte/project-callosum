import CallosumDesktopUI
import CallosumKit
import Foundation
import Testing

@MainActor @Suite struct AssistantResultTests {
    @Test func opensTheAttributedConversationInItsCheckoutAndKeepsBothDrafts() async throws {
        let h = try Harness()
        defer { h.remove() }
        let (responsibility, work) = try await h.open()
        await h.model.selectCheckout(h.resultCheckout, detail: .conversation("check-in")).value
        h.model.draft = "result draft"
        await h.model.selectCheckout(h.sourceCheckout, detail: .newConversation).value
        h.model.draft = "unsent new conversation"
        h.model.assistants.isPresented = true

        await h.model.openAssistantResult(work, in: responsibility).value

        #expect(h.model.selectedCheckout?.path == h.resultCheckout.path)
        #expect(h.model.detail == .conversation("check-in"))
        #expect(h.model.turns.value?.map(\.runID) == ["attributed-run"])
        #expect(h.model.turns.value?.first?.answer == "The saved result")
        #expect(h.model.draft == "result draft")
        #expect(!h.model.assistants.isPresented)
        await h.model.selectCheckout(h.sourceCheckout, detail: .newConversation).value
        #expect(h.model.draft == "unsent new conversation")
        #expect(h.calls.filter { !$0.hasPrefix("read ") && $0 != "host bridge" }.isEmpty)
    }

    @Test(arguments: ["missing", "wrong-conversation", "wrong-run"])
    func unavailableSavedResultDoesNotNavigate(_ mismatch: String) async throws {
        let h = try Harness(response: mismatch)
        defer { h.remove() }
        let (responsibility, work) = try await h.open()
        await h.model.newConversation().value
        h.model.draft = "keep this"
        h.model.assistants.isPresented = true

        await h.model.openAssistantResult(work, in: responsibility).value

        #expect(h.model.assistantResultError?.contains("Saved conversation unavailable") == true)
        #expect(h.model.selectedCheckout?.path == h.sourceCheckout.path)
        #expect(h.model.detail == .newConversation)
        #expect(h.model.draft == "keep this")
        #expect(h.model.assistants.isPresented)
    }

    @Test(arguments: ["not-accepted", "no-link", "unknown-checkout"])
    func nonNavigableWorkExplainsWhyWithoutReadingAConversation(_ kind: String) async throws {
        let h = try Harness(response: kind)
        defer { h.remove() }
        let (responsibility, work) = try await h.open()
        h.model.assistants.isPresented = true
        let reason = switch kind {
        case "not-accepted": "No run was accepted."
        case "no-link": "No saved conversation is linked to this run."
        default: "Select the responsibility’s checkout to open its saved conversation."
        }

        #expect(h.model.assistantResultUnavailable(work, in: responsibility) == reason)
        await h.model.openAssistantResult(work, in: responsibility).value
        #expect(!h.calls.contains { $0.hasPrefix("read conversation ") })
        #expect(h.model.selectedCheckout?.path == h.sourceCheckout.path)
        #expect(h.model.assistants.isPresented)
    }

    @MainActor private struct Harness {
        let fixture: Fixture
        let model: AppModel
        let defaults: UserDefaults
        let suite: String
        let sourceCheckout: Checkout
        let resultCheckout: Checkout

        init(response: String = "saved") throws {
            let fixture = try Fixture()
            self.fixture = fixture
            sourceCheckout = Checkout(path: fixture.checkout.path)
            let canonical = fixture.root.appendingPathComponent("worktree")
            let alias = fixture.root.appendingPathComponent("linked")
            try FileManager.default.createDirectory(at: canonical, withIntermediateDirectories: false)
            try FileManager.default.createSymbolicLink(at: alias, withDestinationURL: canonical)
            resultCheckout = Checkout(path: alias.path)
            let git = try fixture.script("git", #"""
                printf 'worktree %s\nHEAD abc\nbranch refs/heads/main\n\nworktree %s\nHEAD def\ndetached\n\n' '\#(fixture.checkout.path)' '\#(alias.path)'
                """#)
            let workDirectory = response == "unknown-checkout" ? fixture.root.path : canonical.path
            let runID = response == "not-accepted" ? "" : "attributed-run"
            let conversationID = response == "no-link" || response == "not-accepted" ? "" : "check-in"
            let outcome = response == "not-accepted" ? "not_accepted" : "completed"
            let returnedID = response == "wrong-conversation" ? "check-in-longer" : "check-in"
            let returnedRun = response == "wrong-run" ? "unrelated-run" : "attributed-run"
            let tool = try fixture.script("callosum", #"""
                printf '%s\n' "$*" >> '\#(fixture.root.path)/calls'
                case "$1 $2" in
                'read assistants')
                  echo '{"version":1,"assistants":[{"id":"a1","name":"amy","created":"2026-12-20T10:00:00Z"}]}' ;;
                'read assistant')
                  echo '{"version":1,"assistant":{"id":"a1","name":"amy","created":"2026-12-20T10:00:00Z"},"memory":[],"responsibilities":[{"id":"r1","workspace":"\#(workDirectory)","objective":"Check the tests","created":"2026-12-20T10:00:00Z","ended":"2026-12-21T10:00:00Z","memory":[],"work":[{"id":"w1","triggered":"2026-12-20T12:00:00Z","run_id":"\#(runID)","conversation_id":"\#(conversationID)","outcome":"\#(outcome)","live":false}]}]}' ;;
                'read conversations')
                  echo '{"version":1,"conversations":[{"id":"newest-unrelated","state":"completed","updated":"2026-12-21T12:00:00Z"}]}' ;;
                'read conversation')
                  [ "$3" = check-in ] && [ "$(pwd -P)" = '\#(canonical.path)' ] || exit 1
                  if [ '\#(response)' = missing ]; then echo "conversation not found" >&2; exit 1; fi
                  echo '{"version":1,"id":"\#(returnedID)","turns":[{"run_id":"\#(returnedRun)","prompt":"Check the tests","steering":[],"outcome":"completed","answer":"The saved result"}]}' ;;
                'read timeline') echo '{"version":1,"runs":[],"truncated":false}' ;;
                *) exit 2 ;;
                esac
                """#)
            suite = "assistant-result-\(UUID().uuidString)"
            defaults = try #require(UserDefaults(suiteName: suite))
            model = AppModel(defaults: defaults, environment: ["PATH": "", "CALLOSUM_BIN": tool.path], git: git)
        }

        var calls: [String] {
            let log = try? String(contentsOf: fixture.root.appendingPathComponent("calls"), encoding: .utf8)
            return (log ?? "").split(separator: "\n").map(String.init)
        }

        func open() async throws -> (Responsibility, AssistantWork) {
            await model.addProject(fixture.checkout).value
            await model.selectCheckout(sourceCheckout).value
            await model.assistants.reload().value
            await model.assistants.select("amy").value
            let responsibility = try #require(model.assistants.detail.value?.responsibilities.first)
            return (responsibility, try #require(responsibility.work.first))
        }

        func remove() {
            defaults.removePersistentDomain(forName: suite)
            fixture.remove()
        }
    }
}
