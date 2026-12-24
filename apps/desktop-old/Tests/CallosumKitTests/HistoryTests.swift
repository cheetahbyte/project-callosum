@testable import CallosumKit
import Foundation
import Testing

private func runJSON(
    id: String, state: String, outcome: String = "", live: Bool = false,
    finishedAt: String = "null", tools: Bool = true, follows: String = "", grant: String = "null",
    requests: String = "[]", operations: String = "[]", calls: String = "[]", changes: String = "[]", recovery: String = "null"
) -> String {
    #"""
    {"version":1,"run":{
        "run_id":"\#(id)","conversation_id":"conv-a","state":"\#(state)","outcome":"\#(outcome)","live":\#(live),
        "initiator":"user","workspace":"/work/repo","provider":"soma","upstream":"up-1","model":"model \"one\"",
        "started_at":"2026-12-20T10:00:00Z","finished_at":\#(finishedAt),"tools":\#(tools),"retained":false,
        "follows_run_id":"\#(follows)","side_of":"","side_kind":"","handoff_of":"","delegated_by":"","depth":0,
        "legacy_grant":\#(grant),"requests":\#(requests),"operations":\#(operations),"calls":\#(calls),"changes":\#(changes),
        "steering":[{"id":"steer-1","state":"delivered","request_id":"rq-1"}],"children":[],"recovery":\#(recovery),
        "extra":"a field added in version 1"
    }}
    """#
}

private let completedRun = runJSON(
    id: "run-1", state: "completed", outcome: "completed", finishedAt: #""2026-12-20T10:00:05.5Z""#, follows: "run-0",
    grant: #"{"id":"grant-1","mode":"allow_write","scope":"workspace","root":"/work/repo","bounded":true}"#,
    requests: """
        [{"id":"rq-1","number":1,"outcome":"completed","upstream":"reported","finish_reason":"tool_calls",
          "input_tokens":120,"output_tokens":0,"cache_read":0,"cache_write":0},
         {"id":"rq-2","number":2,"outcome":"unknown","upstream":"unknown","finish_reason":"",
          "input_tokens":null,"output_tokens":null,"cache_read":null,"cache_write":null}]
        """,
    operations: """
        [{"id":"op-1","request_id":"rq-1","call_id":"call_1","tool":"write","decision":"allowed",
          "outcome":"ok","effect":"confirmed","shell_status":"","exit_code":null},
         {"id":"op-2","request_id":"rq-2","call_id":"call_2","tool":"shell","decision":"allowed",
          "outcome":"cancelled","effect":"unknown","shell_status":"killed","exit_code":137},
         {"id":"op-3","request_id":"rq-2","call_id":"call_3","tool":"edit","decision":"denied",
          "outcome":"","effect":"none","shell_status":"","exit_code":null}]
        """,
    calls: """
        [{"position":0,"call_id":"call_1","tool":"write","state":"confirmed","operation_id":"op-1","path":"docs/a b.md"},
         {"position":1,"call_id":"call_2","tool":"shell","state":"unknown","operation_id":"op-2","path":""},
         {"position":2,"call_id":"call_4","tool":"read","state":"not_started","operation_id":"","path":""}]
        """,
    changes: """
        [{"operation_id":"op-1","path":"docs/a b.md","created":true,"before":null,"after":{"sha256":"abc123","size":12}}]
        """
)

@Suite struct HistoryTests {
    @Test func inspectsACompletedRun() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["run", "run-1"], json: completedRun)
        let run = try await Callosum(executable: tool, checkout: fixture.checkout).run("run-1")

        #expect(try fixture.arguments(of: "callosum") == ["read", "run", "run-1"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        #expect(run.runID == "run-1")
        #expect(run.conversationID == "conv-a")
        #expect(run.state == "completed")
        #expect(run.outcome == "completed")
        #expect(run.status == "completed")
        #expect(!run.isIncomplete)
        #expect(run.workspace == "/work/repo")
        #expect(run.model == "model \"one\"")
        #expect(run.followsRunID == "run-0")
        #expect(run.startedAt == Date(timeIntervalSince1970: 1_797_760_800))
        #expect(run.finishedAt == Date(timeIntervalSince1970: 1_797_760_805.5))
        #expect(run.tools)
        #expect(run.legacyGrant == RunRecord.LegacyGrant(id: "grant-1", mode: "allow_write", scope: "workspace",
                                                       root: "/work/repo", bounded: true))
        #expect(run.recovery == nil)
    }

    @Test func keepsMissingUsageDistinctFromZero() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["run", "run-1"], json: completedRun)
        let run = try await Callosum(executable: tool, checkout: fixture.checkout).run("run-1")

        #expect(run.requests == [
            RunRecord.Request(id: "rq-1", number: 1, outcome: "completed", upstream: "reported", finishReason: "tool_calls",
                              inputTokens: 120, outputTokens: 0, cacheRead: 0, cacheWrite: 0),
            RunRecord.Request(id: "rq-2", number: 2, outcome: "unknown", upstream: "unknown", finishReason: "",
                              inputTokens: nil, outputTokens: nil, cacheRead: nil, cacheWrite: nil),
        ])
    }

    @Test func readsOperationsCallsChangesAndUnknownEffects() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["run", "run-1"], json: completedRun)
        let run = try await Callosum(executable: tool, checkout: fixture.checkout).run("run-1")

        #expect(run.operations == [
            RunRecord.Operation(id: "op-1", requestID: "rq-1", callID: "call_1", tool: "write", decision: "allowed",
                                outcome: "ok", effect: "confirmed", shellStatus: "", exitCode: nil),
            RunRecord.Operation(id: "op-2", requestID: "rq-2", callID: "call_2", tool: "shell", decision: "allowed",
                                outcome: "cancelled", effect: "unknown", shellStatus: "killed", exitCode: 137),
            RunRecord.Operation(id: "op-3", requestID: "rq-2", callID: "call_3", tool: "edit", decision: "denied",
                                outcome: "", effect: "none", shellStatus: "", exitCode: nil),
        ])
        #expect(run.operations.map(\.isEffectUnknown) == [false, true, false])
        #expect(run.changes == [
            RunRecord.Change(operationID: "op-1", path: "docs/a b.md", created: true, before: nil,
                             after: FileDigest(sha256: "abc123", size: 12)),
        ])
        #expect(run.calls == [
            RunRecord.Call(position: 0, callID: "call_1", tool: "write", state: "confirmed", operationID: "op-1", path: "docs/a b.md"),
            RunRecord.Call(position: 1, callID: "call_2", tool: "shell", state: "unknown", operationID: "op-2", path: ""),
            RunRecord.Call(position: 2, callID: "call_4", tool: "read", state: "not_started", operationID: "", path: ""),
        ])
    }

    @Test(arguments: [false, true])
    func distinguishesLiveFromIncompleteRecords(live: Bool) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["run", "run-2"], json: runJSON(id: "run-2", state: "streaming", live: live, tools: false))
        let run = try await Callosum(executable: tool, checkout: fixture.checkout).run("run-2")

        #expect(run.live == live)
        #expect(run.isIncomplete == !live)
        #expect(run.status == (live ? "live" : "incomplete record"))
        #expect(run.outcome.isEmpty)
        #expect(run.state == "streaming")
        #expect(run.followsRunID.isEmpty)
        #expect(run.finishedAt == nil)
        #expect(run.recovery == nil)
        #expect(run.legacyGrant == nil)
        #expect(!run.tools)
    }

    @Test func readsTheRecoveryDecision() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let json = runJSON(id: "run-3", state: "running_tool", recovery: #"{"disposition":"interrupted","confirmed":1,"unknown":1,"not_started":2}"#)
        let tool = try fixture.readCommand(["run", "run-3"], json: json)
        let run = try await Callosum(executable: tool, checkout: fixture.checkout).run("run-3")

        #expect(!run.isIncomplete)
        #expect(run.status == "interrupted")
        #expect(run.outcome.isEmpty)
        #expect(run.state == "running_tool")
        #expect(run.recovery == RunRecord.Recovery(disposition: "interrupted", confirmed: 1, unknown: 1, notStarted: 2))
    }

    @Test func unknownRunSurfacesTheCommandMessage() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", "echo 'callosum: run run-9 not found' >&2; exit 1")
        await #expect(throws: CommandError.failed(status: 1, stderr: "callosum: run run-9 not found\n")) {
            _ = try await Callosum(executable: tool, checkout: fixture.checkout).run("run-9")
        }
        #expect(try fixture.arguments(of: "callosum") == ["read", "run", "run-9"])
    }

    @Test func listsTheRunsThatChangedAPath() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["changes", "-odd/a b.md"], json: """
            {"version":1,"changes":[
                {"run_id":"run-1","conversation_id":"conv-a","operation_id":"op-1","created":true,
                 "after":{"sha256":"abc123","size":12},"at":"2026-12-20T10:00:05Z"},
                {"run_id":"run-4","conversation_id":"conv-c","operation_id":"op-7","created":false,
                 "after":{"sha256":"def456","size":40},"at":"2026-12-20T13:00:00Z"}
            ]}
            """)
        let changes = try await Callosum(executable: tool, checkout: fixture.checkout).runsChanging("-odd/a b.md")

        #expect(try fixture.arguments(of: "callosum") == ["read", "changes", "-odd/a b.md"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        #expect(changes == [
            PathChange(runID: "run-1", conversationID: "conv-a", operationID: "op-1", created: true,
                       after: FileDigest(sha256: "abc123", size: 12), at: Date(timeIntervalSince1970: 1_797_760_805)),
            PathChange(runID: "run-4", conversationID: "conv-c", operationID: "op-7", created: false,
                       after: FileDigest(sha256: "def456", size: 40), at: Date(timeIntervalSince1970: 1_797_771_600)),
        ])
    }

    @Test func noRunChangedThePathIsEmpty() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["changes", "a.txt"], json: #"{"version":1,"changes":[]}"#)
        let changes = try await Callosum(executable: tool, checkout: fixture.checkout).runsChanging("a.txt")
        #expect(changes.isEmpty)
    }
}
