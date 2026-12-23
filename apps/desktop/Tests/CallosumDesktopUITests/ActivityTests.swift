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

/// A command that shows its work, then waits for the file `finish`.
private let working = #"""
    if [ "$CALLOSUM_ACTIVITY" != stderr ]; then echo 'callosum: activity was not requested' >&2; exit 1; fi
    trap 'echo "activity {\"version\":1,\"run\":\"run-9\",\"operation\":{\"id\":\"op-1\",\"tool\":\"shell\",\"phase\":\"finished\",\"outcome\":\"cancelled\"}}" >&2; echo "run=run-9 outcome=cancelled partial=true" >&2; exit 130' INT
    cat >&2 <<'EOF'
    conversation=conv-a run=run-9
    request=rq-1 number=1
    activity {"version":1,"run":"run-9","requests":1,"usage":{"input":10,"output":5,"cache_read":2,"cache_write":0}}
    state=running_tool
    request=rq-1 operation=op-1 tool=shell phase=started
    activity {"version":1,"run":"run-9","operation":{"id":"op-1","tool":"shell","phase":"started","command":"swift test"}}
    activity {"version":1,"run":"other-run","operation":{"id":"op-x","tool":"shell","phase":"running","command":"unrelated"}}
    activity {"version":1,"run":"child","parent_run":"run-9","operation":{"id":"op-c","tool":"read","phase":"finished","outcome":"ok","path":"a.txt"}}
    activity {"version":1,"run":"run-9","operation":{"id":"op-1","tool":"shell","phase":"running","command":"swift test","stdout":"Building\n","elapsed_ms":960000}}
    EOF
    echo x >> "$root/runs.count"
    while [ ! -e "$root/finish" ]; do sleep 0.02; done
    """#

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

    private func model(_ fixture: Fixture, followUp: String) async throws -> AppModel {
        let tool = try fixture.callosum(followUp: followUp)
        let defaults = try #require(UserDefaults(suiteName: "callosum-activity-\(UUID().uuidString)"))
        let model = AppModel(defaults: defaults, environment: ["CALLOSUM_BIN": tool.path, "PATH": ""])
        await model.selectCheckout(Checkout(path: fixture.checkout.path), detail: .conversation("conv-a")).value
        model.draft = "Run the tests"
        return model
    }

    @Test func showsTheCommandAndOutputWhileItRunsAndStops() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let model = try await model(fixture, followUp: working)
        let sending = try #require(model.requestFollowUp())
        #expect(await eventually { model.followUp?.work.runningOperation?.stdout == "Building\n" })

        let work = try #require(model.followUp?.work)
        #expect(work.operations.map(\.id) == ["op-1", "op-c"], "another run's work is not shown")
        let command = try #require(work.runningOperation)
        #expect(command.command == "swift test")
        #expect(Date().timeIntervalSince(command.started) >= 960, "elapsed time counts from when the command started")
        #expect(work.operations[1].path == "a.txt" && work.operations[1].isDelegated)
        #expect(work.status(model.followUp?.answer ?? "") == "Running commands")
        #expect(ReplyWorkDetails.modelUse(work) == "1 model request · 12 tokens in, 5 out")
        #expect(model.followUp?.lines.contains { $0.text.contains("swift test") || $0.text.contains("Building") } == false,
                "previews stay out of the kept diagnostics")

        // Going elsewhere and back keeps following the same process.
        await model.selectDetail(.newConversation).value
        await model.selectDetail(.conversation("conv-a")).value
        #expect(model.followUp?.work.runningOperation?.id == "op-1")

        model.stopFollowUp()
        await sending.value
        #expect(model.followUp?.exitStatus == 130)
        #expect(model.followUp?.work.operations.first?.state == .cancelled)
        #expect(model.followUp?.failureCause == nil)
        #expect(try String(contentsOf: fixture.root.appendingPathComponent("runs.count"), encoding: .utf8) == "x\n")
    }

    @Test(arguments: [
        ("echo 'run=run-9 outcome=failed partial=true' >&2; echo 'callosum: timeout: the request did not finish before its deadline' >&2; exit 1",
         "timeout: the request did not finish before its deadline"),
        ("kill -9 $$", "Callosum ended without reporting an outcome. The last operation may have taken effect."),
    ])
    func aFailureNamesItsCauseAndLeavesNothingRunning(ending: String, cause: String) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        try fixture.write("", to: "finish")
        let model = try await model(fixture, followUp: working + "\n" + ending)
        await model.requestFollowUp()?.value
        #expect(model.followUp?.failureCause == cause)
        #expect(model.followUp?.work.runningOperation == nil)
        #expect(model.followUp?.work.operations.first?.state == .unconfirmed)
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
        var run = HostedRun(id: "h", checkout: "/c", requestID: nil, text: nil, modelChoice: .init(), isStart: false, phase: .accepted)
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
