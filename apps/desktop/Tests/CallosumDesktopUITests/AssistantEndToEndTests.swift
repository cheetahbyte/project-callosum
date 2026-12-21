@testable import CallosumDesktopUI
import CallosumKit
import Foundation
import Testing

/// The part of what `scripts/desktop-e2e.py` prepared that assistants need.
private struct Prepared: Decodable {
    let callosum, git, project, checkout, assistant, objective, triggerAnswer, triggerPath: String

    static let file = ProcessInfo.processInfo.environment["CALLOSUM_DESKTOP_E2E_ASSISTANT"]
}

/// Waits until `condition` holds, for at most `seconds`.
@MainActor
private func eventually(_ seconds: Int = 20, _ condition: () -> Bool) async -> Bool {
    let deadline = ContinuousClock.now + .seconds(seconds)
    while !condition() {
        if ContinuousClock.now > deadline { return false }
        try? await Task.sleep(for: .milliseconds(20))
    }
    return true
}

/// The assistants model against the real command and a loopback provider,
/// without a window. No credentials other than the fixture's are involved.
@MainActor
@Suite(.enabled(if: Prepared.file != nil, "set by scripts/desktop-e2e.py"), .serialized)
struct AssistantEndToEndTests {
    @Test func createAssignAndTriggerOnlyInTheCheckoutItWasAssignedIn() async throws {
        let file = try #require(Prepared.file)
        let p = try JSONDecoder().decode(Prepared.self, from: Data(contentsOf: URL(fileURLWithPath: file)))
        let suite = "callosum-desktop-e2e-assistants-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        var environment = ProcessInfo.processInfo.environment
        environment["CALLOSUM_BIN"] = p.callosum
        environment["PATH"] = ""
        let model = AppModel(defaults: defaults, environment: environment, git: URL(fileURLWithPath: p.git))
        let assistants = model.assistants

        await model.addProject(URL(fileURLWithPath: p.project, isDirectory: true)).value
        let checkouts = try #require(model.checkouts.value)
        let main = try #require(checkouts.first { $0.path == p.project })
        let worktree = try #require(checkouts.first { $0.path == p.checkout })

        // An empty store is an empty list: no assistant is required.
        await model.selectCheckout(worktree).value
        let setup = ProviderSetupModel()
        let request = ProviderSetupModel.Request(checkout: worktree.url, executable: model.resolved[.callosum])
        await setup.load(request)
        guard case .loaded(let provider) = setup.status(for: request) else {
            Issue.record("Settings could not read checkout readiness")
            return
        }
        #expect(provider.configured && provider.missing.isEmpty)
        #expect(provider.model == "fixture-model" && provider.upstream == "fixture")
        await assistants.reload().value
        #expect(assistants.assistants.value == [])

        assistants.newName = p.assistant
        await assistants.create().value
        #expect(assistants.actionError == nil)
        #expect(assistants.selected == p.assistant)
        #expect(assistants.assistants.value?.map(\.name) == [p.assistant])
        // A duplicate is refused by the command, not by the app.
        assistants.newName = p.assistant
        await assistants.create().value
        #expect(assistants.actionError != nil)

        assistants.objective = p.objective
        await assistants.assign().value
        let responsibility = try #require(assistants.detail.value?.responsibilities.first)
        #expect(assistants.detail.value?.responsibilities.count == 1)
        #expect(responsibility.objective == p.objective && responsibility.isActive && responsibility.work.isEmpty)
        #expect(URL(fileURLWithPath: responsibility.workspace).resolvingSymlinksInPath().path
            == URL(fileURLWithPath: p.checkout).resolvingSymlinksInPath().path)
        #expect(!FileManager.default.fileExists(atPath: p.checkout + "/" + p.triggerPath), "assigning must not start work")

        // From the main checkout the same responsibility is visible but not triggerable.
        await model.selectCheckout(main).value
        await assistants.reload().value
        let seen = try #require(assistants.detail.value?.responsibilities.first)
        #expect(seen.id == responsibility.id && !assistants.canTrigger(seen))
        assistants.requestTrigger(seen)
        #expect(assistants.confirmation == nil)

        // In the worktree it is, after an explicit confirmation.
        await model.selectCheckout(worktree).value
        await assistants.reload().value
        let here = try #require(assistants.detail.value?.responsibilities.first)
        #expect(assistants.canTrigger(here))
        assistants.requestTrigger(here)
        #expect(assistants.confirmation?.checkout == p.checkout)
        #expect(!FileManager.default.fileExists(atPath: p.checkout + "/" + p.triggerPath), "requesting must not start work")
        let finished = try #require(assistants.confirmTrigger())
        await finished.value

        let session = try #require(assistants.session)
        #expect(session.exitStatus == 0 && session.answer == p.triggerAnswer && session.runID != nil)
        #expect(try String(contentsOfFile: p.checkout + "/" + p.triggerPath, encoding: .utf8) == "written by the assistant\n")
        #expect(!FileManager.default.fileExists(atPath: p.project + "/" + p.triggerPath), "the main checkout must not change")
        #expect(await eventually { assistants.detail.value?.responsibilities.first?.work.count == 1 })
        let work = try #require(assistants.detail.value?.responsibilities.first?.work.first)
        #expect(work.outcome == "completed" && work.acceptedRun == session.runID && work.conversationID == session.conversationID)

        // Recreate the model with no trigger session. Only the saved work link
        // can take it to the result, even though another checkout is selected.
        let reopened = AppModel(defaults: defaults, environment: environment, git: URL(fileURLWithPath: p.git))
        await reopened.selectProject(p.project).value
        await reopened.selectCheckout(main, detail: .newConversation).value
        reopened.draft = "not sent"
        reopened.assistants.isPresented = true
        await reopened.assistants.reload().value
        await reopened.assistants.select(p.assistant).value
        #expect(reopened.assistants.session == nil)
        let saved = try #require(reopened.assistants.detail.value?.responsibilities.first)
        let result = try #require(saved.work.first)
        #expect(result == work)

        await reopened.openAssistantResult(result, in: saved).value

        #expect(reopened.selectedCheckout?.path == worktree.path)
        #expect(reopened.detail == .conversation(work.conversationID))
        #expect(reopened.turns.value?.map(\.runID) == [work.runID])
        #expect(reopened.turns.value?.first?.answer == p.triggerAnswer)
        #expect(!reopened.assistants.isPresented)
        await reopened.selectCheckout(main, detail: .newConversation).value
        #expect(reopened.draft == "not sent")

        // Read the same result via the Go inbox adapter, without the assistant panel.
        await reopened.reloadInbox().value
        #expect(reopened.inbox.value == [])
        await reopened.selectCheckout(worktree, detail: .newConversation).value
        reopened.draft = "keep this draft"
        await reopened.reloadInbox().value
        let item = try #require(reopened.inbox.value?.first)
        #expect(item.runID == work.runID && item.conversationID == work.conversationID)
        #expect(reopened.inboxDecision(for: item) == .idle)
        await reopened.showInboxDecision(item).value
        guard case .loaded(let decision?) = reopened.inboxDecision(for: item) else {
            Issue.record("Expected the saved decision brief")
            return
        }
        #expect(decision.finding == "Added trigger.txt.")
        #expect(decision.evidence == "The checkout contains the note.")
        #expect(decision.recommendation == "Review the note.")
        #expect(decision.alternative == "Keep the original file.")
        #expect(reopened.draft == "keep this draft")
        reopened.hideInboxDecision()
        await reopened.openInboxResult(item).value
        #expect(reopened.detail == .conversation(work.conversationID))
        #expect(reopened.turns.value?.first?.answer == p.triggerAnswer)
        await reopened.selectCheckout(worktree, detail: .newConversation).value
        #expect(reopened.draft == "keep this draft")
    }
}
