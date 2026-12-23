@testable import CallosumDesktopUI
@testable import CallosumKit
import Foundation
import Testing

@MainActor
private func eventually(_ condition: () -> Bool) async -> Bool {
    let deadline = ContinuousClock.now + .seconds(15)
    while !condition() {
        if ContinuousClock.now > deadline { return false }
        try? await Task.sleep(for: .milliseconds(10))
    }
    return true
}

private let runningFrames = [
    #"{"cursor":1,"event":{"kind":"request","request":{"number":1}}}"#,
    #"{"cursor":2,"event":{"kind":"state","state":"running_tool"}}"#,
    #"{"cursor":3,"event":{"kind":"tool","tool":{"operation_id":"op-1","name":"shell","phase":"running","elapsed_ms":960000}}}"#,
]

@MainActor
@Suite struct ActivityTests {
    @Test func assistantAvatarReplacesGenericWorkOnly() {
        var work = ReplyWork()
        #expect(!AgentChatTurn.showsLiveWork(work, hasReplyIndicator: true))
        work.noteRequest(number: 1)
        work.phase = "waiting"
        #expect(!AgentChatTurn.showsLiveWork(work, hasReplyIndicator: true))
        #expect(AgentChatTurn.showsLiveWork(work, hasReplyIndicator: false))
    }

    @Test func assistantKeepsRunningAndFailedOperationDetails() {
        var work = ReplyWork()
        work.apply(operation: "op", tool: "shell", phase: "started", outcome: nil)
        #expect(AgentChatTurn.showsLiveWork(work, hasReplyIndicator: true))
        work.apply(operation: "op", tool: "shell", phase: "finished", outcome: "failed")
        #expect(AgentChatTurn.showsLiveWork(work, hasReplyIndicator: true))
    }

    private func model(_ fixture: Fixture) async throws -> AppModel {
        let tool = try fixture.callosum(followUp: "exit 2")
        try fixture.bridge()
        try fixture.write("", to: "host")
        let defaults = try #require(UserDefaults(suiteName: "callosum-activity-\(UUID().uuidString)"))
        let model = AppModel(defaults: defaults, environment: ["CALLOSUM_BIN": tool.path, "PATH": ""])
        await model.selectCheckout(Checkout(path: fixture.checkout.path), detail: .conversation("conv-a")).value
        model.draft = "Run the tests"
        return model
    }

    @Test func followsOperationAcrossNavigationAndExplicitlyCancelsIt() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let model = try await model(fixture)
        try fixture.append(runningFrames, to: "frames-checkout")
        let sending = try #require(model.requestFollowUp())
        try #require(await eventually { model.composerHostedRun?.work.runningOperation?.id == "op-1" })
        let run = try #require(model.composerHostedRun)
        let command = try #require(run.work.runningOperation)
        #expect(command.tool == "shell")
        #expect(Date().timeIntervalSince(command.started) >= 960)
        #expect(run.work.status(run.answer) == "Running commands")
        #expect(run.work.requests == 1)
        #expect(command.command == nil && command.stdout.isEmpty, "the host does not expose payloads")

        await model.selectDetail(.newConversation).value
        await model.selectDetail(.conversation("conv-a")).value
        #expect(model.composerHostedRun?.work.runningOperation?.id == "op-1")
        try fixture.append([#"{"cursor":4,"event":{"kind":"tool","tool":{"operation_id":"op-1","name":"shell","phase":"finished","outcome":"cancelled"}}}"#], to: "frames-checkout")
        await model.stopHostedRun(run.id).value
        await sending.value
        #expect(model.composerHostedRun?.result?.outcome == "cancelled")
        #expect(model.composerHostedRun?.work.operations.first?.state == .cancelled)
        #expect(model.composerHostedRun?.result?.failure == nil)
        #expect(fixture.bridgeRequests().filter { $0["op"] == AnyHashable("start") }.count == 1)
    }

    @Test func aHostFailureNamesItsCauseAndLeavesNothingRunning() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let model = try await model(fixture)
        try fixture.append(runningFrames + [
            #"{"cursor":4,"event":{"kind":"outcome","result":{"outcome":"failed","failure":{"category":"timeout","message":"the request did not finish before its deadline"}}}}"#,
        ], to: "frames-checkout")
        await (try #require(model.requestFollowUp())).value
        #expect(model.composerHostedRun?.result?.failure?.message == "the request did not finish before its deadline")
        #expect(model.composerHostedRun?.work.runningOperation == nil)
        #expect(model.composerHostedRun?.work.operations.first?.state == .unconfirmed)
    }

    /// A command that predates previews still reports its operations.
    @Test func ordinaryProgressShowsOperationsWithoutInventingDetails() throws {
        var session = FollowUpSession(conversationID: nil, isStart: true, checkout: "/c", text: "go")
        for line in ["request=r number=2", "state=running_tool", "request=r operation=o tool=shell phase=started",
                     "request=r operation=o tool=shell phase=finished outcome=ok elapsed=2s truncated=false shell_status=exited exit_code=3",
                     "state=requesting"] {
            session.record(try #require(Progress(line)))
        }
        let operation = try #require(session.work.operations.first)
        #expect(operation.command == nil && operation.problem == "Exit code 3")
        #expect(session.work.status("") == "Waiting for the model…")
        #expect(ReplyWorkDetails.modelUse(session.work) == "2 model requests · Token usage not reported")
    }

    @Test func operationsAreBoundedAndKeepWhatStillRuns() throws {
        var work = ReplyWork()
        for n in 0..<100 {
            let phase = n == 0 ? "running" : "finished"
            work.apply(operation: "op-\(n)", tool: "read", phase: phase, outcome: n == 0 ? nil : "ok")
        }
        #expect(work.operations.count == ReplyWork.operationLimit)
        #expect(work.omittedOperations == 60)
        #expect(work.runningOperation?.id == "op-0" && work.operations.last?.id == "op-99")
    }

    @Test func hostedRunsShowOperationsAndTheirSafeFields() throws {
        var run = HostedRun(id: "h", hostCheckout: "/c", requestID: nil, text: nil, modelChoice: .init(), isStart: false, phase: .accepted)
        for json in [
            #"{"cursor":1,"event":{"kind":"request","request":{"request_id":"r","number":3}}}"#,
            #"{"cursor":2,"event":{"kind":"tool","tool":{"operation_id":"o","request_id":"r","name":"shell","phase":"running","elapsed_ms":30000}}}"#,
        ] { run.apply(try JSONDecoder().decode(HostedFrame.self, from: Data(json.utf8))) }
        #expect(run.work.requests == 3)
        #expect(run.work.runningOperation?.command == nil)
        #expect(Date().timeIntervalSince(try #require(run.work.runningOperation).started) >= 30)
        run.apply(try JSONDecoder().decode(HostedFrame.self, from: Data(#"{"cursor":3,"event":{"kind":"outcome","result":{"outcome":"failed"}}}"#.utf8)))
        #expect(run.work.runningOperation == nil)
    }
}
