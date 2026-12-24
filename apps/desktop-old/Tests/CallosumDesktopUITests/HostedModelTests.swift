@testable import CallosumDesktopUI
import CallosumKit
import Foundation
import Testing

/// A fixture `callosum` with the controllable bridge, and models using it.
@MainActor
private struct HostedHarness {
    let fixture: Fixture
    let suite = "callosum-desktop-hosted-\(UUID().uuidString)"
    let defaults: UserDefaults
    let tool: URL

    init(host: Bool = true, empty: Bool = false) throws {
        fixture = try Fixture()
        defaults = UserDefaults(suiteName: suite)!
        tool = try fixture.callosum(followUp: "exit 0", start: "exit 0", empty: empty)
        try fixture.bridge()
        if host { try fixture.write("", to: "host") }
    }

    var checkout: Checkout { Checkout(path: fixture.checkout.path) }
    var frames: String { "frames-checkout" }

    func model(reconnectAttempts: Int = 5) -> AppModel {
        AppModel(defaults: defaults, environment: ["PATH": "", "CALLOSUM_BIN": tool.path],
                 git: fixture.root.appendingPathComponent("git"),
                 hostReconnectDelay: .milliseconds(10), hostReconnectAttempts: reconnectAttempts)
    }

    func requests(_ op: String) -> [[String: AnyHashable]] {
        fixture.bridgeRequests().filter { $0["op"] == AnyHashable(op) }
    }

    /// The `after` of each observe request, "-" for none.
    var afters: [String] {
        requests("observe").map { $0["after"].map { "\($0)" } ?? "-" }
    }

    /// Whether the local command was launched for a follow-up or a start.
    var launchedLocally: Bool {
        ["followup.log.argv", "start.log.argv"].contains {
            FileManager.default.fileExists(atPath: fixture.root.appendingPathComponent($0).path)
        }
    }

    func remove() {
        defaults.removePersistentDomain(forName: suite)
        fixture.remove()
    }
}

private func text(_ cursor: Int, _ text: String) -> String {
    #"{"cursor":\#(cursor),"event":{"kind":"text","text":"\#(text)"}}"#
}

private func outcome(_ cursor: Int, _ outcome: String = "completed") -> String {
    #"{"cursor":\#(cursor),"event":{"kind":"outcome","result":{"outcome":"\#(outcome)","elapsed_ms":3}}}"#
}

@MainActor
private func eventually(_ condition: () -> Bool) async -> Bool {
    let deadline = ContinuousClock.now + .seconds(5)
    while !condition() {
        if ContinuousClock.now > deadline { return false }
        try? await Task.sleep(for: .milliseconds(10))
    }
    return true
}

/// Sends the draft in the shown composer.
@MainActor
private func send(_ model: AppModel, _ text: String) -> Task<Void, Never>? {
    model.draft = text
    return model.requestFollowUp()
}

@MainActor
@Suite struct HostedModelTests {
    @Test func hostedSkillRefusalKeepsCommandButOnlyTransportsItsMessageAndName() async throws {
        let h = try HostedHarness()
        defer { h.remove() }
        try h.fixture.write("invalid_request", to: "start.mode")
        let model = h.model()
        await model.selectCheckout(h.checkout, detail: .conversation("conv-a")).value
        let original = "/skill review  Check this\nSecond line"
        model.draft = original
        await (try #require(model.requestFollowUp())).value

        let request = try #require(h.requests("start").first)
        #expect(request["prompt"] as? String == "Check this\nSecond line")
        #expect(request["skill"] as? String == "review")
        #expect(request["conversation_id"] as? String == "conv-a")
        #expect(model.draft == original)
    }

    @Test func hostedSkillRetryReusesTheSamePayloadAndClearsTheDraftOnlyOnAcceptance() async throws {
        let h = try HostedHarness()
        defer { h.remove() }
        try h.fixture.write("silent", to: "start.mode")
        let model = h.model()
        await model.selectCheckout(h.checkout, detail: .conversation("conv-a")).value
        let original = "/skill review Check this"
        model.draft = original
        await (try #require(model.requestFollowUp())).value
        let run = try #require(model.composerHostedRun)
        guard case .uncertain = run.phase else { Issue.record("Expected an uncertain start"); return }
        #expect(model.draft == original)

        try h.fixture.write("ok", to: "start.mode")
        try h.fixture.append([outcome(1)], to: h.frames)
        await model.retryHostedStart(run.id).value
        let requests = h.requests("start")
        #expect(requests.count == 2)
        #expect(requests.first == requests.last)
        #expect(requests.last?["skill"] as? String == "review")
        #expect(model.draft.isEmpty)
    }

    @Test func aHostedSkillCommandCannotBecomeTextOnlySteering() async throws {
        let h = try HostedHarness()
        defer { h.remove() }
        try h.fixture.write(#"[{"run_id":"run-checkout","conversation_id":"conv-a","cursor":0,"status":"active"}]"#, to: "runs.json")
        let model = h.model()
        await model.selectCheckout(h.checkout, detail: .conversation("conv-a")).value
        try #require(model.composerSteersHostedRun)
        let original = "/skill review Check this"
        model.draft = original
        await model.steerFromComposer().value
        #expect(model.draft == original)
        #expect(h.requests("steer").isEmpty)

        model.draft = "Keep working"
        await model.steerFromComposer().value
        #expect(h.requests("steer").first?["message"] as? String == "Keep working")
        #expect(model.draft.isEmpty)
        try h.fixture.append([outcome(1)], to: h.frames)
    }

    @Test func aRememberedModelSeedsNewComposersButDoesNotRetargetExistingOnes() async throws {
        let harness = try HostedHarness(host: false)
        defer { harness.remove() }
        let model = harness.model()
        let sol = TurnModelChoice(upstream: "chatgpt", model: "gpt-6.2-sol", effort: .high)
        let custom = TurnModelChoice(upstream: "my-upstream", model: "my-model", effort: .default)
        let otherCheckout = Checkout(path: harness.fixture.root.path)
        await model.selectCheckout(otherCheckout, detail: .newConversation).value
        model.draft = "other checkout draft"
        await model.selectCheckout(harness.checkout, detail: .newConversation).value
        #expect(model.composerModelChoice == .init())
        model.composerModelChoice = sol
        model.rememberComposerModelChoice()

        await model.openConversation("conv-a").value
        #expect(model.composerModelChoice == .init())
        model.composerModelChoice = custom
        await model.newConversation().value
        #expect(model.composerModelChoice == sol)
        await model.selectCheckout(otherCheckout, detail: .newConversation).value
        #expect(model.composerModelChoice == .init())
        #expect(model.draft == "other checkout draft")
        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        #expect(model.composerModelChoice == custom)

        let reopened = harness.model()
        await reopened.selectCheckout(harness.checkout, detail: .newConversation).value
        #expect(reopened.composerModelChoice == sol)
        await reopened.openConversation("conv-a").value
        #expect(reopened.composerModelChoice == .init())
    }

    @Test func hostedSendCapturesTheSnapshotWithoutClearingAnEditedDraft() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        let model = harness.model()
        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        model.draft = "sent message"
        model.composerModelChoice = .init(upstream: "chatgpt", model: "gpt-6.2-sol", effort: .high)
        let started = try #require(model.requestFollowUp())

        let next = TurnModelChoice(upstream: "custom", model: "next", effort: .off)
        model.draft = "edited draft"
        model.composerModelChoice = next
        try harness.fixture.append([outcome(1)], to: harness.frames)
        await started.value

        let request = try #require(harness.requests("start").first)
        #expect(request["upstream"] == AnyHashable("chatgpt") && request["model"] == AnyHashable("gpt-6.2-sol") && request["effort"] == AnyHashable("high"))
        #expect(request["conversation_id"] == AnyHashable("conv-a") && request["prompt"] == AnyHashable("sent message"))
        #expect(model.draft == "edited draft")
        #expect(model.composerModelChoice == next)
    }

    @Test func withoutAHostAStartIsRefusedWithoutRunningLocally() async throws {
        let harness = try HostedHarness(host: false)
        defer { harness.remove() }
        let model = harness.model()
        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value

        #expect(model.hostAvailability == .unavailable("No host serves this checkout."))
        #expect(model.hostAvailability.host == nil)
        model.draft = "again"
        await model.requestFollowUp()?.value
        #expect(!harness.launchedLocally)
        #expect(harness.requests("start").count == 1)
        #expect(model.composerHostedRun?.phase == .refused(code: .unavailable, message: "refused: unavailable"))
        #expect(model.draft == "again")
    }

    @Test func aHostedStartStreamsThenOpensTheSavedConversation() async throws {
        let harness = try HostedHarness(empty: true)
        defer { harness.remove() }
        let model = harness.model()
        await model.selectCheckout(harness.checkout, detail: .newConversation).value
        #expect(model.hostAvailability.host?.durable == true)
        #expect(model.hostAvailability.host != nil)

        model.draft = "build it"
        let task = try #require(model.requestFollowUp())
        #expect(model.draft.isEmpty)
        #expect(await eventually { model.composerHostedRun?.connection == .following })
        let run = try #require(model.composerHostedRun)
        #expect(run.runID == "run-checkout")
        #expect(run.conversationID == "conv-new")
        #expect(run.isActive)

        try harness.fixture.append([text(1, "Hel")], to: harness.frames)
        #expect(await eventually { model.hostedRun(run.id)?.answer == "Hel" })
        model.draft = "typed meanwhile"
        // The host saved the conversation in this checkout.
        try harness.fixture.write(harness.fixture.checkout.path, to: "started")
        try harness.fixture.append([text(2, "lo"), outcome(3)], to: harness.frames)
        await task.value

        let ended = try #require(model.hostedRun(run.id))
        #expect(ended.answer == "Hello")
        #expect(ended.result?.outcome == "completed")
        #expect(ended.connection == .idle)
        #expect(model.detail == .conversation("conv-new"))
        #expect(model.draft == "typed meanwhile")
        #expect(model.activity == ["run-checkout"])
        // Activity lists the ended run from the command's history.
        #expect(model.timeline.value?.runs.first?.runID == "run-checkout")
        let start = try #require(harness.requests("start").first)
        #expect(start["prompt"] == AnyHashable("build it"))
        #expect(start["conversation_id"] == nil)
        #expect(start["upstream"] == nil && start["model"] == nil && start["effort"] == nil)
        #expect(harness.requests("start").count == 1)
        #expect(harness.afters == ["0"])
        #expect(!harness.launchedLocally)
    }

    @Test func aHostedFollowUpContinuesTheConversationAndReloadsIt() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        let model = harness.model()
        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        try harness.fixture.append([text(1, "two"), outcome(2)], to: harness.frames)

        let task = try #require(send(model, "again"))
        // The saved turn appears once the run ends.
        try harness.fixture.write("", to: "sent")
        await task.value

        #expect(harness.requests("start").first?["conversation_id"] == AnyHashable("conv-a"))
        #expect(model.composerHostedRun?.answer == "two")
        #expect(model.turns.value?.map(\.runID) == ["run-7", "run-9"])
        #expect(!harness.launchedLocally)
    }

    @Test func anUncertainStartIsNotResentUntilTheUserRetriesWithTheSameRequestID() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        try harness.fixture.write("silent", to: "start.mode")
        let model = harness.model()
        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value

        model.draft = "again"
        model.composerModelChoice = .init(upstream: " chatgpt ", model: "gpt-6.2-sol", effort: .high)
        let started = try #require(model.requestFollowUp())
        model.draft = "keep this draft"
        model.composerModelChoice = .init(upstream: "custom", model: "next", effort: .off)
        await started.value
        let run = try #require(model.composerHostedRun)
        guard case .uncertain = run.phase else { Issue.record("expected uncertain, got \(run.phase)"); return }
        #expect(model.draft == "keep this draft", "sending the original message preserves newer draft text")
        try await Task.sleep(for: .milliseconds(200))
        #expect(harness.requests("start").count == 1)
        #expect(!harness.launchedLocally, "no fallback to local")

        try harness.fixture.write("ok", to: "start.mode")
        try harness.fixture.append([outcome(1)], to: harness.frames)
        await model.retryHostedStart(run.id).value
        let starts = harness.requests("start")
        #expect(starts.count == 2)
        let expected: [String: AnyHashable] = [
            "version": 1, "op": "start", "request_id": run.id, "conversation_id": "conv-a", "prompt": "again",
            "upstream": "chatgpt", "model": "gpt-6.2-sol", "effort": "high",
        ]
        #expect(starts == [expected, expected])
        #expect(model.draft == "keep this draft")
        #expect(model.hostedRun(run.id)?.result?.outcome == "completed")
    }

    @Test func aStartRefusedBecauseTheHostIsGoneGivesTheTextBackWithoutFallingBack() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        let model = harness.model()
        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        #expect(model.hostAvailability.host != nil)
        try harness.fixture.write("unavailable", to: "start.mode")

        await send(model, "again")?.value
        #expect(model.composerHostedRun?.phase == .refused(code: .unavailable, message: "refused: unavailable"))
        #expect(model.draft == "again")
        #expect(model.hostAvailability.host == nil)
        #expect(!harness.launchedLocally)
    }

    @Test func aBusyConversationOffersItsActiveRunForSteering() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        let model = harness.model()
        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        try harness.fixture.write("conversation_busy", to: "start.mode")
        try harness.fixture.write(#"[{"run_id":"run-live","conversation_id":"conv-a","cursor":1,"status":"active","text":"wor"}]"#, to: "runs.json")

        await send(model, "also check tests")?.value
        #expect(model.draft == "also check tests")
        #expect(await eventually { model.composerHostedRun?.runID == "run-live" })
        let live = try #require(model.composerHostedRun)
        #expect(live.answer == "wor")
        #expect(live.canSteer)
        #expect(!model.canRequestFollowUp, "an active run in this conversation takes steering")

        await model.steerHostedRun(live.id, text: model.draft).value
        #expect(model.hostedRun(live.id)?.steering.map(\.state) == [.accepted(steeringID: "st-1")])
        let steer = try #require(harness.requests("steer").first)
        #expect(steer["run_id"] == AnyHashable("run-live"))
        #expect(steer["message"] == AnyHashable("also check tests"))
    }

    @Test func anUncertainSteeringMessageIsRetriedOnlyOnRequestWithItsRequestID() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        let model = harness.model()
        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        _ = send(model, "go")
        #expect(await eventually { model.composerHostedRun?.connection == .following })
        let id = try #require(model.composerHostedRun?.id)
        try harness.fixture.write("silent", to: "steer.mode")

        await model.steerHostedRun(id, text: "narrow it").value
        let message = try #require(model.hostedRun(id)?.steering.first)
        guard case .uncertain = message.state else { Issue.record("expected uncertain, got \(message.state)"); return }
        #expect(harness.requests("steer").count == 1)

        try harness.fixture.write("ok", to: "steer.mode")
        await model.retrySteering(id, message: message.id).value
        let steers = harness.requests("steer")
        #expect(steers.count == 2)
        #expect(steers[0]["request_id"] == steers[1]["request_id"])
        #expect(model.hostedRun(id)?.steering.first?.state == .accepted(steeringID: "st-1"))
        try harness.fixture.append([outcome(1)], to: harness.frames)
    }

    @Test func aBrokenStreamResumesFromTheLastCursor() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        let model = harness.model()
        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        try harness.fixture.append([text(1, "a"), "DROP", text(2, "b"), outcome(3)], to: harness.frames)

        await send(model, "go")?.value
        #expect(model.composerHostedRun?.answer == "ab")
        #expect(harness.afters == ["0", "1"])
        #expect(harness.requests("start").count == 1)
    }

    @Test func aSnapshotAfterReconnectingReplacesTheText() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        let model = harness.model()
        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        try harness.fixture.append([
            text(1, "stale"), "DROP",
            #"{"cursor":5,"snapshot":{"run_id":"run-checkout","cursor":5,"status":"active","state":"streaming","text":"Hello"}}"#,
            text(6, "!"), outcome(7),
        ], to: harness.frames)

        await send(model, "go")?.value
        #expect(model.composerHostedRun?.answer == "Hello!")
        #expect(model.composerHostedRun?.cursor == 7)
    }

    @Test func followingIsLostAfterRepeatedFailuresUntilTheUserReconnects() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        let model = harness.model(reconnectAttempts: 1)
        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        try harness.fixture.append(["DROP", "DROP"], to: harness.frames)

        await send(model, "go")?.value
        let run = try #require(model.composerHostedRun)
        #expect(run.connection == .lost(HostBridgeError.disconnected.localizedDescription))
        #expect(run.isActive, "the run itself continues in the host")
        #expect(harness.requests("observe").count == 2)

        try harness.fixture.append([text(1, "done"), outcome(2)], to: harness.frames)
        await model.reconnectHostedRun(run.id).value
        #expect(model.hostedRun(run.id)?.answer == "done")
        #expect(model.hostedRun(run.id)?.hasEnded == true)
        #expect(harness.requests("cancel").isEmpty)
    }

    @Test func stopAsksTheHostAndTheRunEndsWithItsOutcome() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        let model = harness.model()
        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        let task = try #require(send(model, "go"))
        #expect(await eventually { model.composerHostedRun?.connection == .following })
        let id = try #require(model.composerHostedRun?.id)

        await model.stopHostedRun(id).value
        #expect(model.hostedRun(id)?.stopRequested == true)
        await task.value
        #expect(model.hostedRun(id)?.result?.outcome == "cancelled")
        #expect(harness.requests("cancel").map { $0["run_id"] } == [AnyHashable("run-checkout")])
    }

    @Test func workContinuesInEachCheckoutWhileAnotherIsSelected() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        let other = harness.fixture.root.appendingPathComponent("other")
        try FileManager.default.createDirectory(at: other, withIntermediateDirectories: true)
        let second = Checkout(path: other.path)
        let model = harness.model()

        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        let first = try #require(send(model, "in the first"))
        await model.selectCheckout(second, detail: .conversation("conv-a")).value
        #expect(model.checkoutHostedRuns.isEmpty)
        let next = try #require(send(model, "in the second"))
        #expect(await eventually { model.hostedRuns.allSatisfy { $0.connection == .following } && model.hostedRuns.count == 2 })

        // The first checkout's run streams and ends while the second is shown.
        try harness.fixture.append([text(1, "one"), outcome(2)], to: harness.frames)
        await first.value
        let done = try #require(model.hostedRuns.first { $0.checkout == harness.checkout.path })
        #expect(done.answer == "one")
        #expect(done.hasEnded)
        #expect(model.checkoutHostedRuns.map(\.runID) == ["run-other"])
        #expect(model.checkoutHostedRuns.first?.isActive == true)

        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        #expect(model.activity == ["run-checkout"])
        #expect(model.composerHostedRun?.answer == "one")

        try harness.fixture.append([outcome(1)], to: "frames-other")
        await next.value
        #expect(harness.requests("cancel").isEmpty)
        #expect(Set(harness.requests("start").map { $0["conversation_id"] }) == [AnyHashable("conv-a")])
    }

    @Test func aNewSessionFindsAndFollowsTheHostsActiveRunsFromTheirCursor() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        try harness.fixture.write(#"[{"run_id":"run-x","conversation_id":"conv-a","cursor":3,"status":"active","state":"running_tool","text":"abc"}]"#, to: "runs.json")
        let model = harness.model()

        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        let found = try #require(model.composerHostedRun)
        #expect(found.runID == "run-x")
        #expect(found.answer == "abc")
        #expect(found.text == nil)
        #expect(await eventually { harness.requests("observe").first?["after"] == AnyHashable(3) })

        try harness.fixture.append([text(3, "ignored"), text(4, "d"), outcome(5)], to: harness.frames)
        #expect(await eventually { model.hostedRun(found.id)?.hasEnded == true })
        #expect(model.hostedRun(found.id)?.answer == "abcd")
        #expect(harness.requests("start").isEmpty)

        // Refreshing again does not follow the same run twice.
        await model.refreshHost().value
        #expect(model.hostedRuns.count == 1)
    }

    @Test func aListFailureAfterStatusIsShownAndClearedByTheNextListing() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        try harness.fixture.write("internal", to: "list.mode")
        try harness.fixture.write(#"[{"run_id":"run-x","conversation_id":"conv-a","cursor":0,"status":"active"}]"#, to: "runs.json")
        let model = harness.model()

        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        #expect(model.hostAvailability.host != nil)
        #expect(model.hostAvailability.host != nil)
        #expect(model.hostListFailure == "list refused: internal")
        #expect(model.hostedRuns.isEmpty)

        try FileManager.default.removeItem(at: harness.fixture.root.appendingPathComponent("list.mode"))
        await model.refreshHost().value
        #expect(model.hostListFailure == nil)
        #expect(model.hostedRuns.map(\.runID) == ["run-x"])
    }

    @Test func aHostGoneBeforeListingIsUnavailable() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        try harness.fixture.write("unavailable", to: "list.mode")
        let model = harness.model()

        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        #expect(model.hostAvailability == .unavailable("list refused: unavailable"))
        #expect(model.hostAvailability.host == nil)
        #expect(model.hostListFailure == nil)
    }

    @Test func dismissingKeepsRunningWorkAndRemovesFinishedWork() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        let model = harness.model()
        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        let task = try #require(send(model, "go"))
        #expect(await eventually { model.composerHostedRun?.connection == .following })
        let id = try #require(model.composerHostedRun?.id)

        model.dismissHostedRun(id)
        #expect(model.hostedRun(id) != nil, "an active run stays listed")
        try harness.fixture.append([outcome(1)], to: harness.frames)
        await task.value
        model.dismissHostedRun(id)
        #expect(model.hostedRun(id) == nil)
    }

    @Test func theComposerSteersItsActiveRunAndClearsTheDraft() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        let model = harness.model()
        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        let task = try #require(send(model, "go"))
        #expect(await eventually { model.composerHostedRun?.connection == .following })
        #expect(model.composerSteersHostedRun)

        model.draft = "use the fixture"
        #expect(!model.canRequestFollowUp)
        #expect(model.requestFollowUp() == nil, "no second start while the run is active")
        await model.steerFromComposer().value
        #expect(model.draft.isEmpty)
        #expect(model.composerHostedRun?.steering.map(\.text) == ["use the fixture"])
        #expect(harness.requests("steer").first?["message"] == AnyHashable("use the fixture"))
        #expect(harness.requests("start").count == 1)

        try harness.fixture.append([outcome(1)], to: harness.frames)
        await task.value
        #expect(!model.composerSteersHostedRun)
    }

    @Test func quittingDetachesWithoutCancelling() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        let model = harness.model()
        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        let task = try #require(send(model, "go"))
        #expect(await eventually { model.composerHostedRun?.connection == .following })

        // What the window does when the app terminates.
        model.prepareToQuit()
        #expect(harness.requests("cancel").isEmpty)
        #expect(model.composerHostedRun?.isActive == true)
        #expect(model.composerHostedRun?.stopRequested == false)
        #expect(model.composerHostedRun?.connection == .lost("Not following: the app stopped following this run."))
        await task.value
    }

    @Test func refusedTextReturnsToItsOwnComposerAfterTheUserMovedOn() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        let model = harness.model()
        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        try harness.fixture.write("busy", to: "start.mode")
        // The host answers only after the user moved to another composer.
        try harness.fixture.write("", to: "start.hold")
        let task = try #require(send(model, "for conv-a"))
        await model.newConversation().value
        model.draft = "something else"
        try FileManager.default.removeItem(at: harness.fixture.root.appendingPathComponent("start.hold"))
        await task.value

        #expect(model.draft == "something else")
        #expect(model.hasDraft("conv-a"))
        await model.openConversation("conv-a").value
        #expect(model.draft == "for conv-a")
    }

    @Test func theBridgesDisconnectedErrorIsFollowedAgainFromTheCursor() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        let model = harness.model()
        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        try harness.fixture.append([text(1, "a"), "DISCONNECT", text(2, "b"), outcome(3)], to: harness.frames)

        await send(model, "go")?.value
        #expect(model.composerHostedRun?.answer == "ab")
        #expect(harness.afters == ["0", "1"])
    }

    @Test func detachingOnTerminationStopsFollowingButNotTheRun() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        let model = harness.model()
        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        _ = send(model, "go")
        #expect(await eventually { model.composerHostedRun?.connection == .following })
        let id = try #require(model.composerHostedRun?.id)

        model.detachHostedRuns()
        guard case .lost = model.hostedRun(id)?.connection else { Issue.record("still following"); return }
        try await Task.sleep(for: .milliseconds(100))
        #expect(harness.requests("cancel").isEmpty)
        #expect(model.hostedRun(id)?.isActive == true)

        // The host still lists it: refreshing follows it again.
        try harness.fixture.write(#"[{"run_id":"run-checkout","conversation_id":"conv-a","cursor":0,"status":"active"}]"#, to: "runs.json")
        await model.refreshHost().value
        #expect(model.hostedRun(id)?.connection == .following)
        try harness.fixture.append([text(1, "done"), outcome(2)], to: harness.frames)
        #expect(await eventually { model.hostedRun(id)?.hasEnded == true })
        #expect(model.hostedRuns.count == 1)
    }

    @Test func aHostedRunMarksItsConversationAndNotifiesWhenItEndsUnseen() async throws {
        let harness = try HostedHarness()
        defer { harness.remove() }
        let model = harness.model()
        var notices: [WorkNotice] = []
        model.onWorkFinished = { notices.append($0) }
        await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
        _ = send(model, "go")
        #expect(await eventually { model.composerHostedRun?.connection == .following })
        #expect(model.isWorking(conversation: "conv-a"))
        #expect(notices.isEmpty)

        try harness.fixture.append([text(1, "done"), outcome(2)], to: harness.frames)
        #expect(await eventually { !notices.isEmpty })
        #expect(!model.isWorking(conversation: "conv-a"))
        #expect(notices.map(\.destination) == [.conversation(id: "conv-a", checkout: harness.fixture.checkout.path)])
        #expect(notices.first?.body.hasPrefix("Finished in") == true)
    }
}
