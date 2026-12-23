@testable import CallosumDesktopUI
import CallosumKit
import Foundation
import Observation
import Synchronization
import Testing

/// A fixture directory, a private defaults suite and fixture binaries.
@MainActor
private struct Harness {
    let fixture: Fixture
    let suite = "callosum-desktop-tests-\(UUID().uuidString)"
    let defaults: UserDefaults

    init() throws {
        fixture = try Fixture()
        defaults = UserDefaults(suiteName: suite)!
    }

    var checkout: Checkout { Checkout(path: fixture.checkout.path) }

    /// A model that finds binaries only through `environment`.
    func model(_ environment: [String: String] = [:]) -> AppModel {
        AppModel(defaults: defaults, environment: ["PATH": ""].merging(environment) { $1 },
                 git: fixture.root.appendingPathComponent("git"))
    }

    func modelWithCallosum(onStart: String = defaultFollowUp, refusal: String? = nil) throws -> AppModel {
        let tool = try callosum(onStart: onStart, refusal: refusal)
        return model(["CALLOSUM_BIN": tool.path])
    }

    func modelForStart(_ onStart: String = defaultStart, refusal: String? = nil) throws -> AppModel {
        let tool = try callosum(onStart: onStart, refusal: refusal, empty: true)
        return model(["CALLOSUM_BIN": tool.path])
    }

    var starts: Int { fixture.bridgeRequests().filter { $0["op"] == AnyHashable("start") }.count }

    @discardableResult
    func callosum(onStart: String = defaultFollowUp, refusal: String? = nil, empty: Bool = false) throws -> URL {
        try fixture.write("", to: "host")
        try fixture.bridge(onStart: onStart, refusal: refusal)
        return try fixture.callosum(followUp: "exit 2", empty: empty)
    }

    func remove() {
        defaults.removePersistentDomain(forName: suite)
        fixture.remove()
    }
}

private let defaultFollowUp = #"""
    run=run-9
    touch "$root/sent"
    cat > "$frames" <<'JSON'
    {"cursor":1,"event":{"kind":"state","state":"streaming"}}
    {"cursor":2,"event":{"kind":"text","text":"Hel"}}
    {"cursor":3,"event":{"kind":"text","text":"lo"}}
    {"cursor":4,"event":{"kind":"outcome","result":{"outcome":"completed"}}}
    JSON
    """#

private let defaultStart = #"""
    run=run-n
    echo '{"cursor":1,"event":{"kind":"text","text":"H"}}' > "$frames"
    """#

private let partialRun = #"""
    run=run-5
    echo '{"cursor":1,"event":{"kind":"text","text":"partial"}}' > "$frames"
    """#

private let refusalMessage = "set SOMA_URL before running inference"

/// Waits until `condition` holds, for at most five seconds.
@MainActor
private func eventually(_ condition: () -> Bool) async -> Bool {
    let deadline = ContinuousClock.now + .seconds(5)
    while !condition() {
        if ContinuousClock.now > deadline { return false }
        try? await Task.sleep(for: .milliseconds(10))
    }
    return true
}

/// Selects the fixture checkout and opens conversation conv-a.
@MainActor
private func openConversation(_ model: AppModel, _ harness: Harness) async {
    await model.selectCheckout(harness.checkout, detail: .conversation("conv-a")).value
}

@MainActor
@Suite struct AppModelTests {
    @Test func revisitingShowsSavedTurnsBeforeRevalidatingAndEvictsOnFailure() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let model = try harness.modelWithCallosum()
        await openConversation(model, harness)
        await model.newConversation().value
        let sent = harness.fixture.root.appendingPathComponent("sent")
        try Data().write(to: sent)

        let refresh = model.openConversation("conv-a")
        #expect(model.turns.value?.map(\.answer) == ["one"])
        await refresh.value
        #expect(model.turns.value?.map(\.answer) == ["one", "two"])

        await model.newConversation().value
        try harness.fixture.script("callosum", "exit 1")
        let failure = model.openConversation("conv-a")
        #expect(model.turns.value?.count == 2)
        await failure.value
        guard case .failed = model.turns else {
            Issue.record("a cached conversation hid a read error")
            return
        }
        await model.newConversation().value
        try harness.callosum()
        let retry = model.openConversation("conv-a")
        #expect(model.turns == .loading)
        await retry.value
        #expect(model.turns.value?.count == 2)
    }

    @Test func selectingACheckoutLoadsItsConversationsInThatDirectory() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let other = harness.fixture.root.appendingPathComponent("other")
        try FileManager.default.createDirectory(at: other, withIntermediateDirectories: true)
        try harness.fixture.script("git", """
            cat <<'EOF'
            worktree \(harness.fixture.checkout.path)
            HEAD 1111111111111111111111111111111111111111
            branch refs/heads/main

            worktree \(other.path)
            HEAD 2222222222222222222222222222222222222222
            detached

            EOF
            """)
        let model = try harness.modelWithCallosum()

        await model.addProject(other).value
        #expect(model.checkouts.value?.map(\.path) == [harness.fixture.checkout.path, other.path])
        #expect(model.checkouts.value?.last?.isDetached == true)
        #expect(model.selectedCheckout?.path == other.path, "prefer the project directory over Git’s first checkout")
        #expect(model.detail == .newConversation)
        #expect(model.conversations.value?.map(\.id) == ["conv-a"])
        #expect(try harness.fixture.directory(of: "conversations") == other.path)

        let first = try #require(model.checkouts.value?.first)
        await model.selectCheckout(first).value
        #expect(model.conversations.value?.map(\.id) == ["conv-a"])
        #expect(try harness.fixture.directory(of: "conversations") == harness.fixture.checkout.path)
        #expect(try harness.fixture.arguments(of: "conversations") == ["read", "conversations"])
    }

    @Test func aDirectoryOutsideARepositoryIsItsOwnCheckoutAndIsSelected() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        try harness.fixture.script("git", "echo 'fatal: not a git repository' >&2; exit 128")
        let model = try harness.modelWithCallosum()

        await model.addProject(harness.fixture.checkout).value
        #expect(model.selectedCheckout?.path == harness.fixture.checkout.path)
        #expect(model.conversations.value?.map(\.id) == ["conv-a"])
        #expect(try harness.fixture.directory(of: "callosum") == harness.fixture.checkout.path)
    }

    @Test func aSlowProjectReadCannotReplaceTheNextProjectsEmptyList() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let other = harness.fixture.root.appendingPathComponent("empty")
        try FileManager.default.createDirectory(at: other, withIntermediateDirectories: true)
        let marker = harness.fixture.root.appendingPathComponent("slow-read-started")
        let tool = try harness.fixture.script("callosum", #"""
            case "$1:$2" in
              read:threads)
                if [ "$(pwd -P)" = '\#(harness.fixture.checkout.path)' ]; then
                  touch '\#(marker.path)'
                  sleep 0.6
                  echo '{"version":1,"threads":[{"id":"old","workspace":"\#(harness.fixture.checkout.path)","title":"Earlier project","state":"completed","updated":"2026-12-20T10:00:00Z"}]}'
                else
                  echo '{"version":1,"threads":[]}'
                fi ;;
              read:conversations) echo '{"version":1,"conversations":[]}' ;;
              *) exit 2 ;;
            esac
            """#)
        let model = harness.model(["CALLOSUM_BIN": tool.path])

        let slow = model.addProject(harness.fixture.checkout)
        #expect(await eventually { FileManager.default.fileExists(atPath: marker.path) })
        #expect(model.projectThreads == .loading)
        await model.addProject(other).value
        await slow.value

        #expect(model.selectedCheckout?.path == other.path)
        #expect(model.detail == .newConversation)
        #expect(model.projectThreads == .loaded([]))
        model.draft = "don't send yet"
        await model.openAdjacentConversation(1).value
        #expect(model.detail == .newConversation)
        #expect(model.draft == "don't send yet")
        #expect(model.composerHostedRun == nil)
    }

    @Test func aRemovedCheckoutNeverOpensItsThreadInAnotherDirectory() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let linked = harness.fixture.root.appendingPathComponent("linked")
        try FileManager.default.createDirectory(at: linked, withIntermediateDirectories: true)
        try harness.fixture.script("git", #"""
            printf 'worktree %s\n\nworktree %s\n' '\#(harness.fixture.checkout.path)' '\#(linked.path)'
            """#)
        let tool = try harness.fixture.script("callosum", #"""
            case "$1:$2" in
              read:threads)
                echo '{"version":1,"threads":[{"id":"linked-chat","workspace":"\#(linked.path)","title":"Linked work","state":"completed","updated":"2026-12-20T10:00:00Z"}]}' ;;
              read:conversation)
                pwd -P > '\#(harness.fixture.root.path)/opened'
                echo '{"version":1,"id":"linked-chat","turns":[]}' ;;
              read:conversations) echo '{"version":1,"conversations":[]}' ;;
              *) exit 2 ;;
            esac
            """#)
        let model = harness.model(["CALLOSUM_BIN": tool.path])
        await model.addProject(harness.fixture.checkout).value
        let thread = try #require(model.projectThreads.value?.first)
        model.draft = "main draft"
        await model.openThread(thread).value
        #expect(model.selectedCheckout?.path == linked.path)
        #expect(model.detail == .conversation("linked-chat"))
        #expect(model.turns == .loaded([]))
        let opened = harness.fixture.root.appendingPathComponent("opened")
        #expect(try String(contentsOf: opened, encoding: .utf8) == linked.path + "\n")

        await model.selectCheckout(harness.checkout, detail: .newConversation).value
        try FileManager.default.removeItem(at: linked)
        try FileManager.default.removeItem(at: opened)
        await model.openThread(thread).value
        await model.openAdjacentConversation(1).value

        #expect(model.selectedCheckout?.path == harness.fixture.checkout.path)
        #expect(model.detail == .newConversation)
        #expect(model.draft == "main draft")
        #expect(!FileManager.default.fileExists(atPath: opened.path), "no transcript was read in the wrong checkout")
    }

    @Test func missingCallosumIsUnavailableUntilItIsSet() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let model = harness.model()

        await openConversation(model, harness)
        #expect(model.callosum == nil)
        #expect(model.conversations == .idle)
        #expect(model.turns == .idle)
        #expect(model.review == .loaded(.missing(path: nil)))
        model.draft = "hello"
        #expect(!model.canRequestFollowUp)
        #expect(model.requestFollowUp() == nil)

        let tool = try harness.callosum()
        await model.setBinaryPath(.callosum, tool.path).value
        #expect(model.conversations.value?.map(\.id) == ["conv-a"])
        #expect(model.turns.value?.count == 1)
    }

    @Test(arguments: [
        (#"{"version":2,"other_payload":true}"#, "command and desktop app versions differ"),
        ("not JSON", "did not return valid JSON"),
    ])
    func readErrorsShowAnExplanationInsteadOfAnEmptyList(json: String, explanation: String) async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let tool = try harness.fixture.script("callosum", """
            [ "$1:$2" = read:conversations ] || exit 2
            cat <<'JSON'
            \(json)
            JSON
            """)
        let model = harness.model(["CALLOSUM_BIN": tool.path])

        await model.selectCheckout(harness.checkout).value

        guard case .failed(let message) = model.conversations else {
            Issue.record("Expected conversation loading to fail")
            return
        }
        #expect(message.contains(explanation))
    }

    @Test func aMissingReviewHelperLeavesConversationsWorking() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let model = try harness.modelWithCallosum()

        await openConversation(model, harness)
        #expect(model.resolved[.review] == nil)
        #expect(model.review == .loaded(.missing(path: nil)))
        #expect(model.conversations.value?.map(\.id) == ["conv-a"])
        #expect(model.turns.value?.count == 1)
    }

    @Test func aChangedFileOffersTheRunsThatChangedItAndAddsThemToActivity() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        try harness.fixture.script("callosum-review", """
            echo '{"root":"/r","head":"abc","branch":"main","extra":1,"files":[{"path":"a.txt","status":"modified","diff":"+x","truncated":true}]}'
            """)
        let model = try harness.modelWithCallosum()

        await model.selectCheckout(harness.checkout).value
        guard case .loaded(.ready(let snapshot)) = model.review else {
            Issue.record("expected a review, got \(model.review)")
            return
        }
        #expect(snapshot.files.map(\.path) == ["a.txt"])
        #expect(try harness.fixture.arguments(of: "callosum-review") == ["--cwd", harness.fixture.checkout.path])

        await model.selectDetail(.file("a.txt")).value
        #expect(model.selectedFile?.truncated == true)
        #expect(try harness.fixture.arguments(of: "callosum") == ["read", "changes", "a.txt"])
        #expect(model.fileRuns.value?.map(\.runID) == ["run-7", "run-6"])
        #expect(model.activity == ["run-7", "run-6"])

        await model.openRun("run-6").value
        #expect(model.inspectorTab == .activity)
        #expect(model.detail == .run("run-6"))
        #expect(try harness.fixture.arguments(of: "callosum") == ["read", "run", "run-6"])
        #expect(model.run.value?.runID == "run-6")
        #expect(model.run.value?.status == "incomplete record")
    }

    @Test func oneSendStartsTheFollowUpAndClearsItsDraftImmediately() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let model = try harness.modelWithCallosum()
        await openConversation(model, harness)
        model.draft = "first line\nsecond line"
        let sent = try #require(model.requestFollowUp())
        #expect(model.draft.isEmpty)
        #expect(model.composerHostedRun?.phase == .sending)
        #expect(!model.canRequestFollowUp)
        await sent.value
        #expect(model.composerHostedRun?.text == "first line\nsecond line")
    }

    @Test func aFollowUpUsesTheBridgeAndNeverAddsAToolOverride() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let model = try harness.modelWithCallosum()
        await openConversation(model, harness)

        model.draft = "-v hello"
        #expect(harness.starts == 0)
        await model.requestFollowUp()?.value
        let request = try #require(harness.fixture.bridgeRequests().first { $0["op"] == AnyHashable("start") })
        #expect(request["conversation_id"] == AnyHashable("conv-a") && request["prompt"] == AnyHashable("-v hello"))
        #expect(request["tool"] == nil && request["tools"] == nil)
        #expect(try String(contentsOf: harness.fixture.root.appendingPathComponent("start.cwd"), encoding: .utf8) == harness.fixture.checkout.path + "\n")
    }

    @Test func theAnswerAndRunStreamIntoTheModelAndTheConversationIsReloaded() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let model = try harness.modelWithCallosum(onStart: #"""
            run=run-9
            touch "$root/sent"
            cat > "$frames" <<'JSON'
            {"cursor":1,"event":{"kind":"diagnostic","diagnostic":{"kind":"unknown_effect","run_id":"run-2","operation_id":"op-2","tool":"shell"}}}
            {"cursor":2,"event":{"kind":"state","state":"streaming"}}
            {"cursor":3,"event":{"kind":"text","text":"Hel"}}
            JSON
            """#)
        await openConversation(model, harness)
        #expect(model.turns.value?.count == 1)

        model.draft = "again"
        let task = try #require(model.requestFollowUp())
        #expect(model.draft.isEmpty)
        #expect(model.composerHostedRun?.phase == .sending)
        #expect(!model.canRequestFollowUp)
        try #require(await eventually { model.composerHostedRun?.answer == "Hel" })
        #expect(model.composerHostedRun?.state == "streaming")
        try harness.fixture.append([#"{"cursor":4,"event":{"kind":"text","text":"lo"}}"#,
                                    #"{"cursor":5,"event":{"kind":"outcome","result":{"outcome":"completed"}}}"#], to: "frames-checkout")
        await task.value

        let session = try #require(model.composerHostedRun)
        #expect(session.answer == "Hello")
        #expect(session.runID == "run-9")
        #expect(session.state == nil)
        #expect(session.diagnostics.first?.kind == "unknown_effect" && session.diagnostics.first?.operationID == "op-2")
        #expect(session.result?.outcome == "completed")
        #expect(model.activity == ["run-9"])
        #expect(model.turns.value?.map(\.runID) == ["run-7", "run-9"])
        #expect(model.turns.value?.map(\.prompt) == ["first", "again"])
        #expect(model.turns.value?.map(\.outcome) == ["completed", "cancelled"])
        #expect(model.turns.value?.map(\.answer) == ["one", "two"])
        #expect(model.conversations.value?.map(\.id) == ["conv-a", "conv-b"])

        model.dismissHostedRun(session.id)
        #expect(model.composerHostedRun == nil)
    }

    @Test func aReloadedLocalRunAppearsOnceWithProgressEvenWhenItFailed() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let model = try harness.modelWithCallosum()
        await openConversation(model, harness)
        let turns = try #require(model.turns.value)
        let turn = try #require(turns.first)
        var session = FollowUpSession(conversationID: "conv-a", isStart: false,
                                      checkout: harness.fixture.checkout.path, text: turn.prompt)
        session.answer = turn.answer
        session.lines = [.verbatim("failure details")]
        session.runID = turn.runID
        for status: Int32? in [nil, 0, 1, 130] {
            session.exitStatus = status
            let rows = TranscriptRow.rows(turns, session: session)
            #expect(rows.count == 1)
            #expect(rows.first?.saved == turn)
            #expect(rows.first?.local == session)
        }
        // Identical content isn't proof that an execution is the same one.
        for id: String? in [nil, "another-run"] {
            session.runID = id
            let rows = TranscriptRow.rows(turns, session: session)
            #expect(rows.count == 2)
            #expect(rows.first?.local == nil)
            #expect(rows.last?.local == session)
        }
    }

    @Test func activityIsTheCheckoutsSavedRunsAcrossConversationsNotTheSessionsKnownRuns() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let model = try harness.modelWithCallosum()
        await model.selectCheckout(harness.checkout).value

        #expect(model.activity.isEmpty, "nothing was opened or sent in this session")
        let runs = try #require(model.timeline.value?.runs)
        #expect(runs.map(\.runID) == ["run-b1", "run-7"])
        #expect(runs.map(\.conversationID) == ["conv-b", "conv-a"])
        #expect(runs[0].status == "interrupted" && runs[0].unknown == 1 && runs[0].paths == ["a.txt"])

        // A run links to its conversation and opens as a run.
        await model.openConversation(runs[0].conversationID).value
        #expect(model.detail == .conversation("conv-b"))
        await model.selectDetail(.run("run-b1")).value
        #expect(model.detail == .run("run-b1"))

        // A new session, with no memory of this one, lists the same runs.
        let later = try harness.modelWithCallosum()
        await later.selectCheckout(harness.checkout).value
        #expect(later.timeline.value?.runs.map(\.runID) == ["run-b1", "run-7"])
        #expect(later.activity.isEmpty)
    }

    @Test func aFollowUpAppearsInTheTimelineFromTheCommandsHistory() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let model = try harness.modelWithCallosum()
        await openConversation(model, harness)
        #expect(model.timeline.value?.runs.map(\.runID) == ["run-b1", "run-7"])

        model.draft = "again"
        await model.requestFollowUp()?.value
        #expect(model.timeline.value?.runs.map(\.runID) == ["run-9", "run-b1", "run-7"])
        #expect(model.timeline.value?.runs.first?.status == "cancelled")
    }

    @Test func aTimelineFailureIsShownAndDoesNotBreakConversations() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let tool = try harness.fixture.script("callosum", """
            if [ "$2" = timeline ]; then echo 'history is locked' >&2; exit 1; fi
            printf '%s\\n' '{"version":1,"conversations":[]}'
            """)
        let model = harness.model(["CALLOSUM_BIN": tool.path])
        await model.selectCheckout(harness.checkout).value
        guard case .failed(let message) = model.timeline else {
            Issue.record("timeline = \(model.timeline)")
            return
        }
        #expect(message.contains("history is locked"))
        #expect(model.conversations.value?.isEmpty == true)
    }

    @Test func stopInterruptsTheFollowUp() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let model = try harness.modelWithCallosum(onStart: partialRun)
        await openConversation(model, harness)

        model.draft = "long task"
        let task = try #require(model.requestFollowUp())
        #expect(await eventually { model.composerHostedRun?.answer == "partial" })
        let start = ContinuousClock.now
        await model.stopHostedRun(try #require(model.composerHostedRun?.id)).value
        await task.value

        #expect(ContinuousClock.now - start < .seconds(5))
        #expect(model.composerHostedRun?.result?.outcome == "cancelled")
        #expect(model.composerHostedRun?.stopRequested == true)
        #expect(harness.fixture.bridgeRequests().contains { $0["op"] == AnyHashable("cancel") && $0["run_id"] == AnyHashable("run-5") })
        #expect(model.activity == ["run-5"])
        #expect(model.draft.isEmpty, "a run was accepted, so the text is in the conversation")
    }

    @Test func aRefusedFollowUpSurfacesItsStatusAndMessageAndReturnsTheText() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        try harness.fixture.write("invalid_request", to: "start.mode")
        let model = try harness.modelWithCallosum(refusal: refusalMessage)
        await openConversation(model, harness)

        model.draft = "go"
        await model.requestFollowUp()?.value

        #expect(model.composerHostedRun?.phase == .refused(code: .invalidRequest, message: refusalMessage))
        #expect(model.composerHostedRun?.runID == nil)
        #expect(model.activity.isEmpty)
        #expect(model.draft == "go")
        #expect(model.turns.value?.count == 1)
    }

    @Test func aNewConversationStartsWithOneSendAndOpensWhenSaved() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let model = try harness.modelForStart()
        await model.selectCheckout(harness.checkout).value
        #expect(model.conversations == .loaded([]))

        await model.newConversation().value
        #expect(model.detail == .newConversation)
        #expect(!model.canRequestFollowUp)
        model.draft = "resume"
        #expect(harness.starts == 0)
        let task = try #require(model.requestFollowUp())
        #expect(model.draft.isEmpty)
        #expect(model.composerHostedRun?.phase == .sending)
        #expect(model.composerHostedRun?.conversationID == nil)
        // The stream is shown while the start is still on the new-conversation page.
        #expect(await eventually { model.composerHostedRun?.answer == "H" })
        #expect(model.detail == .newConversation)
        #expect(model.composerHostedRun?.conversationID == "conv-new")
        #expect(model.composerHostedRun?.runID == "run-n")
        try harness.fixture.write(harness.checkout.path, to: "started")
        try harness.fixture.append([#"{"cursor":2,"event":{"kind":"text","text":"i"}}"#,
                                    #"{"cursor":3,"event":{"kind":"outcome","result":{"outcome":"completed"}}}"#], to: "frames-checkout")
        await task.value

        #expect(harness.fixture.bridgeRequests().first { $0["op"] == AnyHashable("start") }?["prompt"] == AnyHashable("resume"))
        #expect(try String(contentsOf: harness.fixture.root.appendingPathComponent("start.cwd"), encoding: .utf8) == harness.checkout.path + "\n")
        #expect(harness.starts == 1)
        #expect(model.composerHostedRun?.answer == "Hi")
        #expect(model.composerHostedRun?.result?.outcome == "completed")
        #expect(model.conversations.value?.map(\.id) == ["conv-new"])
        #expect(model.detail == .conversation("conv-new"))
        #expect(model.turns.value?.map(\.runID) == ["run-n"])
        #expect(model.activity == ["run-n"])
    }

    @Test func aRunMarksItsConversationAndNotifiesOnlyWhenNobodyWatches() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let model = try harness.modelWithCallosum()
        var notices: [WorkNotice] = []
        model.onWorkFinished = { notices.append($0) }
        await openConversation(model, harness)

        model.isWindowActive = true
        model.draft = "again"
        let watched = try #require(model.requestFollowUp())
        #expect(model.isWorking(conversation: "conv-a"))
        await watched.value
        #expect(!model.isWorking(conversation: "conv-a"))
        #expect(notices.isEmpty, "the user saw it finish")

        model.isWindowActive = false
        model.draft = "again"
        await model.requestFollowUp()?.value
        #expect(notices.map(\.destination) == [.conversation(id: "conv-a", checkout: harness.fixture.checkout.path)])
        #expect(notices.first?.body.hasPrefix("Finished in") == true)
    }

    @Test func aFailedRunSaysSoAndItsNoticeOpensTheConversation() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let model = try harness.modelWithCallosum(onStart: #"""
            run=run-9
            echo '{"cursor":1,"event":{"kind":"outcome","result":{"outcome":"failed"}}}' > "$frames"
            """#)
        var notices: [WorkNotice] = []
        model.onWorkFinished = { notices.append($0) }
        await openConversation(model, harness)
        model.draft = "again"
        await model.requestFollowUp()?.value

        let notice = try #require(notices.first)
        #expect(notices.count == 1)
        #expect(notice.body.hasPrefix("Couldn\u{2019}t finish"))
        await model.newConversation().value
        await model.open(notice.destination).value
        #expect(model.detail == .conversation("conv-a"))
    }

    @Test func aRefusedStartKeepsTheDraftAndStaysOnTheNewConversation() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        try harness.fixture.write("invalid_request", to: "start.mode")
        let model = try harness.modelForStart(refusal: refusalMessage)
        await model.selectCheckout(harness.checkout).value
        await model.newConversation().value
        model.draft = "first line\nsecond line"
        await model.requestFollowUp()?.value

        #expect(harness.starts == 1)
        #expect(model.composerHostedRun?.phase == .refused(code: .invalidRequest, message: refusalMessage))
        #expect(model.composerHostedRun?.conversationID == nil)
        #expect(model.draft == "first line\nsecond line")
        #expect(model.detail == .newConversation)
        #expect(model.conversations == .loaded([]))
        #expect(model.activity.isEmpty)
    }

    @Test func quittingBeforeAdmissionDoesNotSendCancel() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        try harness.fixture.write("invalid_request", to: "start.mode")
        try harness.fixture.write("", to: "start.hold")
        let model = try harness.modelForStart(refusal: refusalMessage)
        await model.selectCheckout(harness.checkout, detail: .newConversation).value
        model.draft = "long task"
        let task = try #require(model.requestFollowUp())
        try #require(await eventually { harness.starts == 1 })
        #expect(model.composerHostedRun?.canStop == false)
        model.prepareToQuit()
        try FileManager.default.removeItem(at: harness.fixture.root.appendingPathComponent("start.hold"))
        await task.value
        #expect(!harness.fixture.bridgeRequests().contains { $0["op"] == AnyHashable("cancel") })
        #expect(model.draft == "long task")
        #expect(model.detail == .newConversation)
    }

    @Test func stoppingAnAcceptedStartOpensTheSavedConversation() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let model = try harness.modelForStart(#"""
            run=run-n
            echo '{"cursor":1,"event":{"kind":"text","text":"partial"}}' > "$frames"
            """#)
        await model.selectCheckout(harness.checkout).value
        await model.newConversation().value
        model.draft = "long task"
        let task = try #require(model.requestFollowUp())
        #expect(await eventually { model.composerHostedRun?.answer == "partial" })
        try harness.fixture.write(harness.checkout.path, to: "started")
        model.draft = "typed while it ran"
        await model.stopHostedRun(try #require(model.composerHostedRun?.id)).value
        await task.value

        #expect(model.composerHostedRun?.result?.outcome == "cancelled")
        #expect(model.detail == .conversation("conv-new"))
        #expect(model.draft == "typed while it ran", "text typed during the run moves with the conversation")
    }

    @Test func twoNamedWorktreesStayIndependentInTheSidebar() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let source = harness.checkout.path
        let alpha = harness.fixture.root.appendingPathComponent("alpha worktree")
        let beta = harness.fixture.root.appendingPathComponent("beta worktree")
        let tool = try harness.fixture.script("coding-cli", #"""
            root='\#(harness.fixture.root.path)'
            alpha='\#(alpha.path)'; beta='\#(beta.path)'
            case "$1 $2" in
              'host bridge')
                req=$(cat)
                field() { printf '%s' "$req" | sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p"; }
                case "$(field op)" in
                  status) echo '{"version":1,"host":{"instance_id":"coding","pid":1,"durable":true,"workspace":"/w"}}' ;;
                  list) echo '{"version":1,"runs":[]}' ;;
                  start)
                    conv=$(field conversation_id)
                    if [ -n "$conv" ]; then
                      [ "$conv" = alpha ] || exit 2
                      [ "$(pwd -P)" = "$root/$conv worktree" ] || exit 2
                      cd '\#(source)' || exit 2 # bridge resolves the saved conversation's owner
                      pwd -P > "$root/resume-$conv"
                      printf '{"version":1,"run":{"run_id":"next-%s","conversation_id":"%s","workspace":"%s","owner_workspace":"%s","cursor":0,"status":"ended","result":{"outcome":"completed"}}}\n' "$conv" "$conv" "$root/$conv worktree" '\#(source)'
                      exit 0
                    fi
                    name=$(field name)
                    [ "$(pwd -P)" = '\#(source)' ] && [ "$(field branch)" = "$name" ] || exit 2
                    [ "$(field revision)" = HEAD ] && [ "$(field machine)" = local ] || exit 2
                    case "$req" in *'"worktree":true'*) ;; *) exit 2 ;; esac
                    mkdir "$root/$name worktree" || exit 2
                    printf '{"version":1,"run":{"run_id":"run-%s","conversation_id":"%s","workspace":"%s","owner_workspace":"%s","cursor":0,"status":"active"}}\n' "$name" "$name" "$root/$name worktree" '\#(source)' ;;
                  observe)
                    name=$(field run_id); name=${name#run-}
                    [ "$(pwd -P)" = '\#(source)' ] || exit 2
                    printf '{"version":1,"frame":{"cursor":1,"event":{"kind":"text","text":"streaming %s"}}}\n' "$name"
                    while [ -d "$root" ] && [ ! -f "$root/release-$name" ]; do sleep 0.02; done
                    [ -f "$root/release-$name" ] || exit 1
                    printf '{"version":1,"frame":{"cursor":2,"event":{"kind":"outcome","result":{"outcome":"%s"}}}}\n' "$(cat "$root/release-$name")" ;;
                  steer)
                    pwd -P > "$root/steer-$(field run_id)"
                    printf '%s' "$(field message)" > "$root/steering-text"
                    echo '{"version":1,"steering_id":"steer-1"}' ;;
                  cancel)
                    name=$(field run_id); name=${name#run-}
                    [ "$(pwd -P)" = '\#(source)' ] || exit 2
                    echo cancelled > "$root/release-$name"
                    printf '{"version":1,"run":{"run_id":"run-%s","cursor":0,"status":"stopping"}}\n' "$name" ;;
                  *) exit 2 ;;
                esac; exit 0 ;;
              'read threads')
                printf '{"version":1,"threads":['
                separator=''
                for name in alpha beta; do
                  [ -d "$root/$name worktree" ] || continue
                  printf '%s{"id":"%s","workspace":"%s/%s worktree","title":"%s","state":"streaming","updated":"2026-12-20T12:00:00Z"}' "$separator" "$name" "$root" "$name" "$name"
                  separator=','
                done
                printf ']}\n'; exit 0 ;;
              'read conversations') echo '{"version":1,"conversations":[]}'; exit 0 ;;
              'read conversation') printf '{"version":1,"id":"%s","turns":[]}\n' "$3"; exit 0 ;;
            esac
            exit 2
            """#)
        try harness.fixture.script("git", #"""
            printf 'worktree %s\nHEAD 1234\nbranch refs/heads/main\n\n' '\#(source)'
            for path in '\#(alpha.path)' '\#(beta.path)'; do
              [ ! -d "$path" ] || printf 'worktree %s\nHEAD 1234\ndetached\n\n' "$path"
            done
            """#)
        let model = harness.model(["CALLOSUM_BIN": tool.path])
        await model.selectProject(source).value
        model.composerStartOptions = .init(name: "alpha", worktree: true, branch: "alpha", revision: "HEAD", machine: "local")
        model.draft = "first prompt"
        let first = try #require(model.requestFollowUp())
        try #require(await eventually { model.composerHostedRun?.answer == "streaming alpha" && model.detail == .conversation("alpha") })
        #expect(model.selectedCheckout?.path == alpha.path)
        await model.newConversation().value
        model.draft = "do not start in the busy checkout"
        #expect(model.requestFollowUp() == nil)

        await model.selectCheckout(harness.checkout, detail: .newConversation).value
        model.composerStartOptions = .init(name: "beta", worktree: true, branch: "beta", revision: "HEAD", machine: "local")
        model.draft = "second prompt"
        let second = try #require(model.requestFollowUp())
        defer { try? Data().write(to: harness.fixture.root.appendingPathComponent("release-beta")) }
        try #require(await eventually {
            model.composerHostedRun?.answer == "streaming beta" && model.projectThreads.value?.count == 2
        })
        #expect(model.selectedCheckout?.path == beta.path)
        #expect(model.isWorking(conversation: "alpha"))
        #expect(model.isWorking(conversation: "beta"))
        let alphaThread = try #require(model.projectThreads.value?.first { $0.title == "alpha" })
        await model.openThread(alphaThread).value
        #expect(model.detail == .conversation("alpha"))
        #expect(model.composerHostedRun?.answer == "streaming alpha")
        model.draft = "steer alpha only"
        await model.steerFromComposer().value
        #expect(try String(contentsOf: harness.fixture.root.appendingPathComponent("steer-run-alpha"), encoding: .utf8)
            .trimmingCharacters(in: .whitespacesAndNewlines) == source)
        #expect(try String(contentsOf: harness.fixture.root.appendingPathComponent("steering-text"), encoding: .utf8) == "steer alpha only")
        #expect(model.canStopReply(in: alphaThread))
        model.stopReply(in: alphaThread)
        await first.value
        #expect(model.composerHostedRun?.result?.outcome == "cancelled")
        #expect(!model.isWorking(conversation: "alpha"))
        #expect(model.isWorking(conversation: "beta"))

        let fresh = harness.model(["CALLOSUM_BIN": tool.path])
        await fresh.selectProject(source).value
        let savedAlpha = try #require(fresh.projectThreads.value?.first { $0.id == "alpha" })
        await fresh.openThread(savedAlpha).value
        fresh.draft = "continue alpha"
        await (try #require(fresh.requestFollowUp())).value
        #expect(try String(contentsOf: harness.fixture.root.appendingPathComponent("resume-alpha"), encoding: .utf8)
            .trimmingCharacters(in: .whitespacesAndNewlines) == source)
        #expect(fresh.composerHostedRun?.checkout == alpha.path)
        try harness.fixture.write("completed", to: "release-beta")
        await second.value
    }

    @Test func aStartStaysInItsCheckoutWhenTheSelectionChanges() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let other = harness.fixture.root.appendingPathComponent("other")
        try FileManager.default.createDirectory(at: other, withIntermediateDirectories: true)
        let model = try harness.modelForStart()
        await model.selectCheckout(harness.checkout).value
        await model.newConversation().value
        model.draft = "go"
        let task = try #require(model.requestFollowUp())
        await model.selectCheckout(Checkout(path: other.path)).value
        await model.newConversation().value
        model.draft = "other draft"
        #expect(model.canRequestFollowUp, "an independent checkout can start its own chat")
        try harness.fixture.write(harness.checkout.path, to: "started")
        try harness.fixture.append([#"{"cursor":2,"event":{"kind":"outcome","result":{"outcome":"completed"}}}"#], to: "frames-checkout")
        await task.value

        #expect(harness.starts == 1)
        #expect(try String(contentsOf: harness.fixture.root.appendingPathComponent("start.cwd"), encoding: .utf8) == harness.checkout.path + "\n")
        #expect(model.selectedCheckout?.path == other.path)
        #expect(model.detail == .newConversation)
        #expect(model.draft == "other draft")
        #expect(model.conversations == .loaded([]))
        #expect(model.knownRuns[harness.fixture.checkout.path] == ["run-n"])
        #expect(model.activity.isEmpty)

        await model.selectCheckout(harness.checkout).value
        #expect(model.conversations.value?.map(\.id) == ["conv-new"])
    }

    @Test func resultsForAnEarlierSelectionAreIgnored() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let slow = harness.fixture.root.appendingPathComponent("slow")
        try FileManager.default.createDirectory(at: slow, withIntermediateDirectories: true)
        let tool = try harness.fixture.script("callosum", #"""
            case "$1:$2" in
              read:conversations)
                if [ "$(pwd -P)" = '\#(slow.path)' ]; then
                  sleep 1
                  echo '{"version":1,"conversations":[{"id":"conv-slow","updated":"2026-12-20T10:00:00Z","state":"completed"}]}'
                else
                  echo '{"version":1,"conversations":[{"id":"conv-fast","updated":"2026-12-20T10:00:00Z","state":"completed"}]}'
                fi ;;
              read:conversation)
                sleep 1
                echo '{"version":1,"id":"conv-slow","turns":[{"run_id":"run-slow","prompt":"slow","answer":"slow","outcome":"completed","steering":[]}]}' ;;
              *) exit 2 ;;
            esac
            """#)
        let model = harness.model(["CALLOSUM_BIN": tool.path])

        let first = model.selectCheckout(Checkout(path: slow.path), detail: .conversation("conv-slow"))
        let second = model.selectCheckout(harness.checkout)
        await second.value
        await first.value

        #expect(model.selectedCheckout?.path == harness.fixture.checkout.path)
        #expect(model.conversations.value?.map(\.id) == ["conv-fast"])
        #expect(model.detail == nil)
        #expect(model.turns == .idle)
    }

    @Test func onlyChosenPathsArePersisted() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        try harness.fixture.script("git", "exit 128")
        let tool = try harness.callosum()
        let model = harness.model()
        model.setBinaryPath(.callosum, tool.path)
        #expect(model.callosum == tool)

        await model.addProject(harness.fixture.checkout).value
        await model.selectDetail(.conversation("conv-a")).value
        model.draft = "a private prompt"
        await model.requestFollowUp()?.value
        #expect(model.composerHostedRun?.result?.outcome == "completed")
        model.addRun("run-1")

        let stored = try #require(harness.defaults.persistentDomain(forName: harness.suite))
        #expect(Set(stored.keys) == ["projects", "binary.callosum"])
        #expect(stored["projects"] as? [String] == [harness.fixture.checkout.path])
        #expect(stored["binary.callosum"] as? String == tool.path)

        let restored = harness.model()
        #expect(restored.projects == [harness.fixture.checkout.path])
        #expect(restored.binaryPaths == [.callosum: tool.path])
        #expect(restored.callosum == tool)
        #expect(restored.activity.isEmpty)

        restored.removeProject(harness.fixture.checkout.path)
        restored.setBinaryPath(.callosum, "  ")
        #expect(harness.defaults.persistentDomain(forName: harness.suite)?["binary.callosum"] == nil)
        #expect(harness.defaults.stringArray(forKey: "projects") == [])
    }

    @Test func reselectingTheCurrentProjectKeepsStateVisibleWhileRefreshing() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let release = harness.fixture.root.appendingPathComponent("release-refresh")
        let refreshStarted = harness.fixture.root.appendingPathComponent("refresh-started")
        let updated = harness.fixture.root.appendingPathComponent("updated")
        let tool = try harness.fixture.script("callosum", #"""
            case "$1:$2" in
              read:threads)
                if [ -f '\#(updated.path)' ]; then
                  touch '\#(refreshStarted.path)'
                  while [ ! -f '\#(release.path)' ]; do sleep 0.02; done
                  echo '{"version":1,"threads":[{"id":"t1","workspace":"\#(harness.fixture.checkout.path)","title":"First","state":"completed","updated":"2026-12-20T10:00:00Z"},{"id":"t2","workspace":"\#(harness.fixture.checkout.path)","title":"Second","state":"completed","updated":"2026-12-20T11:00:00Z"}]}'
                else
                  echo '{"version":1,"threads":[{"id":"t1","workspace":"\#(harness.fixture.checkout.path)","title":"First","state":"completed","updated":"2026-12-20T10:00:00Z"}]}'
                fi ;;
              read:conversations) echo '{"version":1,"conversations":[]}' ;;
              *) exit 2 ;;
            esac
            """#)
        let model = harness.model(["CALLOSUM_BIN": tool.path])
        await model.addProject(harness.fixture.checkout).value
        #expect(model.selectedCheckout?.path == harness.fixture.checkout.path)
        #expect(model.projectThreads.value?.map(\.id) == ["t1"])

        FileManager.default.createFile(atPath: updated.path, contents: nil)
        let refresh = model.selectProject(harness.fixture.checkout.path)
        #expect(model.selectedCheckout?.path == harness.fixture.checkout.path)
        #expect(model.checkouts.value?.map(\.path) == [harness.fixture.checkout.path])
        #expect(model.projectThreads.value?.map(\.id) == ["t1"])
        #expect(await eventually { FileManager.default.fileExists(atPath: refreshStarted.path) })
        #expect(model.projectThreads.value?.map(\.id) == ["t1"])
        #expect(model.selectedCheckout?.path == harness.fixture.checkout.path)

        FileManager.default.createFile(atPath: release.path, contents: nil)
        await refresh.value
        #expect(model.projectThreads.value?.map(\.id) == ["t1", "t2"])
    }

    @Test func switchingToACachedProjectShowsThreadsImmediatelyAndClearsCacheOnRemove() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let other = harness.fixture.root.appendingPathComponent("other")
        try FileManager.default.createDirectory(at: other, withIntermediateDirectories: true)
        let release = harness.fixture.root.appendingPathComponent("release-cached-refresh")
        let started = harness.fixture.root.appendingPathComponent("cached-refresh-started")
        let v2 = harness.fixture.root.appendingPathComponent("v2")
        let tool = try harness.fixture.script("callosum", #"""
            case "$1:$2" in
              read:threads)
                if [ "$(pwd -P)" = '\#(harness.fixture.checkout.path)' ]; then
                  if [ -f '\#(v2.path)' ]; then
                    touch '\#(started.path)'
                    while [ ! -f '\#(release.path)' ]; do sleep 0.02; done
                    echo '{"version":1,"threads":[{"id":"t-new","workspace":"\#(harness.fixture.checkout.path)","title":"Updated","state":"completed","updated":"2026-12-20T12:00:00Z"}]}'
                  else
                    echo '{"version":1,"threads":[{"id":"t-old","workspace":"\#(harness.fixture.checkout.path)","title":"Cached","state":"completed","updated":"2026-12-20T10:00:00Z"}]}'
                  fi
                else
                  echo '{"version":1,"threads":[]}'
                fi ;;
              read:conversations) echo '{"version":1,"conversations":[]}' ;;
              *) exit 2 ;;
            esac
            """#)
        let model = harness.model(["CALLOSUM_BIN": tool.path])
        await model.addProject(harness.fixture.checkout).value
        #expect(model.projectThreads.value?.map(\.id) == ["t-old"])

        await model.addProject(other).value
        #expect(model.projectThreads == .loaded([]))

        FileManager.default.createFile(atPath: v2.path, contents: nil)
        let back = model.selectProject(harness.fixture.checkout.path)
        #expect(model.projectThreads.value?.map(\.id) == ["t-old"])
        #expect(model.checkouts.value?.map(\.path) == [harness.fixture.checkout.path])
        #expect(await eventually { FileManager.default.fileExists(atPath: started.path) })
        #expect(model.projectThreads.value?.map(\.id) == ["t-old"])

        FileManager.default.createFile(atPath: release.path, contents: nil)
        await back.value
        #expect(model.projectThreads.value?.map(\.id) == ["t-new"])

        model.removeProject(harness.fixture.checkout.path)
        let afterRemove = model.selectProject(harness.fixture.checkout.path)
        #expect(model.projectThreads == .loading)
        await afterRemove.value
        #expect(model.projectThreads.value?.map(\.id) == ["t-new"])
    }

    @Test func coldSelectProjectLoadsThreadsInParallelWithCheckoutsWithoutDuplicateCall() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let threadsRan = harness.fixture.root.appendingPathComponent("threads-ran")
        let countFile = harness.fixture.root.appendingPathComponent("threads-count")
        try harness.fixture.script("git", #"""
            # Wait until callosum read threads has already started, proving parallelism.
            i=0
            while [ ! -f '\#(threadsRan.path)' ] && [ "$i" -lt 100 ]; do
              sleep 0.02
              i=$((i + 1))
            done
            if [ ! -f '\#(threadsRan.path)' ]; then exit 1; fi
            printf 'worktree %s\n' '\#(harness.fixture.checkout.path)'
            """#)
        let tool = try harness.fixture.script("callosum", #"""
            case "$1:$2" in
              read:threads)
                echo 1 >> '\#(countFile.path)'
                touch '\#(threadsRan.path)'
                echo '{"version":1,"threads":[{"id":"t1","workspace":"\#(harness.fixture.checkout.path)","title":"Parallel","state":"completed","updated":"2026-12-20T10:00:00Z"}]}' ;;
              read:conversations) echo '{"version":1,"conversations":[]}' ;;
              *) exit 2 ;;
            esac
            """#)
        let model = harness.model(["CALLOSUM_BIN": tool.path])
        await model.addProject(harness.fixture.checkout).value
        #expect(model.selectedCheckout?.path == harness.fixture.checkout.path)
        #expect(model.projectThreads.value?.map(\.id) == ["t1"])
        let lines = try String(contentsOf: countFile, encoding: .utf8)
            .split(whereSeparator: \.isNewline)
        #expect(lines.count == 1, "expected a single read threads invocation, got \(lines.count)")
    }

    @Test func aPrefetchedChatShowsItsTranscriptAtOnceAndStillRefreshes() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let updated = harness.fixture.root.appendingPathComponent("updated")
        let tool = try harness.fixture.script("callosum", #"""
            case "$1:$2" in
              read:threads) echo '{"version":1,"threads":[{"id":"t1","workspace":"\#(harness.fixture.checkout.path)","title":"First","state":"completed","updated":"2026-12-20T10:00:00Z"}]}' ;;
              read:conversations) echo '{"version":1,"conversations":[]}' ;;
              read:conversation)
                answer=old; [ -f '\#(updated.path)' ] && answer=new
                printf '{"version":1,"id":"t1","turns":[{"run_id":"r1","prompt":"p","steering":[],"outcome":"completed","answer":"%s"}]}\n' "$answer" ;;
              *) exit 2 ;;
            esac
            """#)
        let model = harness.model(["CALLOSUM_BIN": tool.path])
        await model.addProject(harness.fixture.checkout).value
        await model.prefetchTurns().value
        #expect(model.detail == .newConversation)
        #expect(model.turns == .idle)

        FileManager.default.createFile(atPath: updated.path, contents: nil)
        let thread = try #require(model.projectThreads.value?.first)
        let refresh = model.openThread(thread)
        #expect(model.turns.value?.map(\.answer) == ["old"])
        await refresh.value
        #expect(model.turns.value?.map(\.answer) == ["new"])
    }

    @Test func theWindowTitleNamesWhatIsShown() async throws {
        let harness = try Harness()
        defer { harness.remove() }
        let model = harness.model([:])
        #expect(model.detailTitle == "Callosum")
        await model.addProject(harness.fixture.checkout).value
        #expect(model.detailTitle == "New Conversation")
        #expect(model.detailSubtitle == (harness.fixture.checkout.path as NSString).abbreviatingWithTildeInPath)
        await model.selectDetail(.conversation("unknown")).value
        #expect(model.detailTitle == "Conversation")
        await model.selectDetail(.file("a/b.txt")).value
        #expect(model.detailTitle == "b.txt")
        #expect(model.detailSubtitle.isEmpty)
    }

    @Test func closingNoAssistantChatDoesNotInvalidateTheWindow() throws {
        let harness = try Harness()
        defer { harness.remove() }
        let model = harness.model([:])
        let invalidated = Mutex(false)
        withObservationTracking { _ = model.showingAssistantChat } onChange: { invalidated.withLock { $0 = true } }
        model.closeAssistantChat()
        #expect(!invalidated.withLock { $0 })
    }

    @Test func missingTokenCountsAreNotZero() {
        #expect(formatTokens(nil) == "\u{2014}")
        #expect(formatTokens(0) == "0")
    }
}