@testable import CallosumDesktopUI
import CallosumKit
import Foundation
import Testing

/// What `scripts/desktop-e2e.py` prepared: real binaries, a temporary Git
/// project with a linked worktree, a saved conversation in that worktree and
/// a loopback provider in the environment. Absent, the suite is skipped.
private struct Prepared: Decodable {
    let callosum, review, git, project, checkout, conversation, prompt, answer: String
    let followUp, followUpAnswer, mainOnlyPath: String
    /// The first message of a conversation started in the main checkout.
    let start, startAnswer, startedPath: String
    let changedPath: String
    /// The first message of a second assignment in a created checkout.
    let second, secondAnswer, secondPath: String
    /// Where the command creates checkouts.
    let workspaces: String
    /// Review paths and their porcelain status expected in the worktree.
    let reviewFiles: [String: String]
    let branch: String

    static let file = ProcessInfo.processInfo.environment["CALLOSUM_DESKTOP_E2E"]

    static func load() throws -> Prepared {
        try JSONDecoder().decode(Prepared.self, from: Data(contentsOf: URL(fileURLWithPath: try #require(file))))
    }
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

/// The app model against the real command, helper and Git, without a window.
@MainActor
@Suite(.enabled(if: Prepared.file != nil, "set by scripts/desktop-e2e.py"), .serialized)
struct EndToEndTests {
    @Test func inspectReviewAndFollowUpInTheExactCheckout() async throws {
        let p = try Prepared.load()
        let suite = "callosum-desktop-e2e-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        var environment = ProcessInfo.processInfo.environment
        environment["CALLOSUM_BIN"] = p.callosum
        environment["CALLOSUM_REVIEW_BIN"] = p.review
        environment["PATH"] = ""
        let model = AppModel(defaults: defaults, environment: environment, git: URL(fileURLWithPath: p.git))
        #expect(model.resolved[.callosum]?.path == p.callosum)
        #expect(model.resolved[.review]?.path == p.review)

        var hosts: [Process] = []
        defer { for host in hosts where host.isRunning { host.terminate(); host.waitUntilExit() } }
        func serve(_ path: String) async throws {
            let checkout = URL(fileURLWithPath: path, isDirectory: true)
            let executable = URL(fileURLWithPath: p.callosum)
            let process = Process()
            process.executableURL = executable
            process.currentDirectoryURL = checkout
            process.arguments = ["host", "serve"]
            process.standardOutput = FileHandle.nullDevice
            try process.run()
            hosts.append(process)
            let deadline = ContinuousClock.now + .seconds(10)
            let bridge = HostBridge(executable: executable, checkout: checkout, timeout: .seconds(1))
            while (try? await bridge.status()) == nil {
                try #require(process.isRunning && ContinuousClock.now < deadline, "host for \(path) did not answer")
                try await Task.sleep(for: .milliseconds(50))
            }
        }
        try await serve(p.checkout)
        try await serve(p.project)

        // Opening a project lands on its own checkout, even with linked worktrees.
        await model.addProject(URL(fileURLWithPath: p.project, isDirectory: true)).value
        let checkouts = try #require(model.checkouts.value)
        #expect(Set(checkouts.map(\.path)) == [p.project, p.checkout])
        let main = try #require(checkouts.first { $0.path == p.project })
        let worktree = try #require(checkouts.first { $0.path == p.checkout })
        #expect(worktree.branch == p.branch)

        // The main checkout has no conversation and only its own change.
        #expect(model.selectedCheckout?.path == main.path)
        #expect(model.detail == .newConversation)
        #expect(model.conversations == .loaded([]))
        #expect(model.timeline.value?.runs.isEmpty == true, "the main checkout has no saved runs")
        guard case .loaded(.ready(let mainReview)) = model.review else {
            Issue.record("main review: \(model.review)")
            return
        }
        #expect(mainReview.root == p.project)
        #expect(mainReview.files.map(\.path) == [p.mainOnlyPath])

        // A project chat opens its own checkout without a branch-selection step.
        let threads = try #require(model.projectThreads.value)
        #expect(threads.map(\.id) == [p.conversation])
        let thread = try #require(threads.first)
        #expect(thread.workspace == p.checkout)
        #expect(thread.title == "Add the feature note.")
        await model.openThread(thread).value
        #expect(model.selectedCheckout == worktree)
        #expect(model.detail == .conversation(p.conversation))
        let listed = try #require(model.conversations.value)
        #expect(listed.map(\.id) == [p.conversation])
        #expect(listed.first?.state == "completed")
        // Activity is the worktree's saved history, though nothing was opened this session.
        #expect(model.activity.isEmpty)
        let saved = try #require(model.timeline.value?.runs)
        #expect(saved.count == 1)
        #expect(saved.first?.conversationID == p.conversation)
        #expect(saved.first?.status == "completed")
        #expect(saved.first?.changes == 1)
        #expect(saved.first?.paths == [p.changedPath])
        #expect(saved.first?.live == false)
        guard case .loaded(.ready(let review)) = model.review else {
            Issue.record("worktree review: \(model.review)")
            return
        }
        #expect(review.root == p.checkout)
        #expect(review.branch == p.branch)
        #expect(Dictionary(uniqueKeysWithValues: review.files.map { ($0.path, $0.status) }) == p.reviewFiles)
        #expect(review.files.allSatisfy { !$0.truncated })

        // The transcript is exact, including lines that look like labels.
        let turns = try #require(model.turns.value)
        #expect(turns.map(\.prompt) == [p.prompt])
        #expect(turns.map(\.answer) == [p.answer])
        let firstRun = try #require(turns.first?.runID)
        #expect(saved.first?.runID == firstRun)
        #expect(model.title(of: p.conversation) == p.prompt.split(separator: "\n").first.map(String.init))

        // A changed file leads to the run and conversation responsible, and
        // back to the conversation with its unsent draft.
        model.draft = "unsent"
        await model.selectDetail(.file(p.changedPath)).value
        let changes = try #require(model.fileRuns.value)
        #expect(changes.map(\.runID) == [firstRun])
        #expect(changes.map(\.conversationID) == [p.conversation])
        await model.openRun(firstRun).value
        let run = try #require(model.run.value)
        #expect(run.conversationID == p.conversation)
        #expect(run.workspace == p.checkout)
        #expect(run.tools)
        #expect(run.legacyGrant == nil)
        #expect(run.changes.map(\.path) == [p.changedPath])
        await model.returnToConversation().value
        #expect(model.detail == .conversation(p.conversation))
        #expect(model.draft == "unsent")
        #expect(model.turns.value?.map(\.prompt) == [p.prompt])
        model.draft = ""

        // The running worktree host owns the follow-up.
        await model.openConversation(p.conversation).value
        let catalog = try await model.discoverModels()
        let entry = try #require(catalog.matching("SECOND").first)
        #expect(entry.efforts == [.high])
        model.composerModelChoice = .init(upstream: entry.upstream, model: entry.id, effort: entry.efforts.first)
        model.draft = p.followUp
        #expect(model.composerHostedRun == nil)
        let sent = try #require(model.requestFollowUp())
        await sent.value
        let session = try #require(model.composerHostedRun)
        #expect(session.result?.outcome == "completed", "follow-up phase: \(session.phase)")
        #expect(session.answer == p.followUpAnswer)
        let followRun = try #require(session.runID)
        #expect(followRun != firstRun)
        #expect(model.knownRuns[p.checkout]?.contains(followRun) == true)

        // The reloaded conversation has the follow-up as its second turn, and
        // the timeline lists both runs of it, newest first.
        #expect(await eventually { model.turns.value?.count == 2 })
        #expect(await eventually { model.timeline.value?.runs.count == 2 })
        #expect(model.timeline.value?.runs.map(\.runID) == [followRun, firstRun])
        #expect(model.timeline.value?.runs.map(\.conversationID) == [p.conversation, p.conversation])
        let after = try #require(model.turns.value)
        #expect(after.map(\.prompt) == [p.prompt, p.followUp])
        #expect(after.last?.answer == p.followUpAnswer)
        #expect(after.last?.runID == followRun)
        await model.openRun(followRun).value
        let follow = try #require(model.run.value)
        #expect(follow.workspace == p.checkout)
        #expect(follow.outcome == "completed")
        #expect(follow.followsRunID == firstRun)

        // A new conversation started in the empty main checkout runs there only
        // and opens once it is saved.
        await model.selectCheckout(main).value
        #expect(model.conversations == .loaded([]))
        await model.newConversation().value
        model.draft = p.start
        let starting = try #require(model.requestFollowUp())
        #expect(model.requestFollowUp() == nil, "a second send starts nothing")
        await starting.value
        let started = try #require(model.composerHostedRun)
        #expect(started.result?.outcome == "completed", "start phase: \(started.phase)")
        #expect(started.answer == p.startAnswer)
        // The real command previewed its work to this app while it ran.
        let written = try #require(started.work.operations.first { $0.tool == "write" })
        #expect(written.path == p.startedPath && written.state == .succeeded)
        #expect(started.work.requests == 2)
        let newConversation = try #require(started.conversationID)
        let startRun = try #require(started.runID)
        #expect(newConversation != p.conversation)
        #expect(model.detail == .conversation(newConversation))
        #expect(model.conversations.value?.map(\.id) == [newConversation])
        #expect(await eventually { model.turns.value?.count == 1 })
        #expect(model.turns.value?.map(\.prompt) == [p.start])
        #expect(model.turns.value?.map(\.answer) == [p.startAnswer])
        #expect(model.turns.value?.map(\.runID) == [startRun])
        #expect(model.knownRuns[p.project] == [startRun])
        #expect(await eventually { model.timeline.value?.runs.map(\.runID) == [startRun] })
        #expect(model.timeline.value?.runs.first?.conversationID == newConversation)
        await model.openRun(startRun).value
        #expect(model.run.value?.workspace == p.project)
        #expect(model.run.value?.followsRunID == "")
        #expect(model.run.value?.changes.map(\.path) == [p.startedPath])

        // The worktree still has only its own conversation.
        await model.selectCheckout(worktree).value
        #expect(model.conversations.value?.map(\.id) == [p.conversation])
        #expect(model.timeline.value?.runs.map(\.runID) == [followRun, firstRun], "the main checkout's run is not listed here")

        // A second, clean checkout of the main one is created and selected,
        // with a new conversation; its review shows no changes at the main
        // checkout's commit, and the main checkout keeps its own change. The
        // main checkout's draft and the inspector are kept.
        await model.selectCheckout(main).value
        await model.newConversation().value
        model.draft = "draft in main"
        model.isInspectorShown = true
        model.inspectorTab = .review
        let base = try #require(model.checkouts.value?.first { $0.path == p.project }?.head)
        let creating = try #require(model.createWorkspace())
        await creating.value
        let created = try #require(model.workspaceCreation.value, "creation: \(model.workspaceCreation)")
        #expect(created.base == base)
        #expect(created.source == p.project)
        #expect((created.path as NSString).deletingLastPathComponent == p.workspaces)
        #expect(Set(model.checkouts.value?.map(\.path) ?? []) == [p.project, p.checkout, created.path])
        #expect(model.selectedCheckout?.path == created.path)
        #expect(model.selectedCheckout?.isDetached == true)
        #expect(model.detail == .newConversation)
        #expect(model.draft == "")
        #expect(model.isInspectorShown)
        #expect(model.inspectorTab == .review)
        #expect(model.conversations == .loaded([]))
        guard case .loaded(.ready(let createdReview)) = model.review else {
            Issue.record("created checkout review: \(model.review)")
            return
        }
        #expect(createdReview.root == created.path)
        #expect(createdReview.head == base)
        #expect(createdReview.files.isEmpty)

        // The second assignment runs in the created checkout only.
        try await serve(created.path)
        model.draft = p.second
        let secondStart = try #require(model.requestFollowUp())
        await secondStart.value
        let second = try #require(model.composerHostedRun)
        #expect(second.result?.outcome == "completed", "second assignment phase: \(second.phase)")
        #expect(second.answer == p.secondAnswer)
        let secondConversation = try #require(second.conversationID)
        #expect(model.detail == .conversation(secondConversation))
        await model.reloadReview().value
        guard case .loaded(.ready(let afterReview)) = model.review else {
            Issue.record("created checkout review after the assignment: \(model.review)")
            return
        }
        #expect(afterReview.files.map(\.path) == [p.secondPath])
        #expect(afterReview.files.map(\.status) == ["??"])

        // In the created checkout, its changed file leads to the second
        // assignment's run and back to that conversation with its draft.
        #expect(await eventually { model.turns.value?.count == 1 })
        let secondRun = try #require(model.turns.value?.first?.runID)
        // Its Activity lists only the second assignment's run.
        #expect(await eventually { model.timeline.value?.runs.map(\.runID) == [secondRun] })
        #expect(model.timeline.value?.runs.first?.conversationID == secondConversation)
        model.draft = "unsent in the created checkout"
        await model.selectDetail(.file(p.secondPath)).value
        #expect(model.fileRuns.value?.map(\.runID) == [secondRun])
        #expect(model.fileRuns.value?.map(\.conversationID) == [secondConversation])
        await model.openRun(secondRun).value
        #expect(model.run.value?.workspace == created.path)
        #expect(model.run.value?.changes.map(\.path) == [p.secondPath])
        #expect(model.canReturnToConversation)
        await model.returnToConversation().value
        #expect(model.detail == .conversation(secondConversation))
        #expect(model.draft == "unsent in the created checkout")

        // The main checkout keeps its own conversation, change and draft.
        await model.selectCheckout(main).value
        #expect(model.hasDraft(nil))
        await model.newConversation().value
        #expect(model.draft == "draft in main")
        #expect(model.conversations.value?.map(\.id) == [newConversation])
        #expect(await eventually { model.timeline.value?.runs.map(\.runID) == [startRun] }, "the created checkout's run is not listed here")
        guard case .loaded(.ready(let mainAfter)) = model.review else {
            Issue.record("main review after: \(model.review)")
            return
        }
        #expect(mainAfter.files.map(\.path).sorted() == [p.mainOnlyPath, p.startedPath].sorted())
    }
}
