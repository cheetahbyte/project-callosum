import CallosumKit
import Foundation
import Testing

/// A fixture `callosum` whose `host bridge` appends each stdin request to
/// `requests.ndjson`, then runs `body` with the request in `$req`.
private func bridge(_ fixture: Fixture, _ body: String) throws -> URL {
    try fixture.script("callosum", """
        root='\(fixture.root.path)'
        [ "$1" = host ] && [ "$2" = bridge ] && [ $# -eq 2 ] || { echo 'unexpected invocation' >&2; exit 2; }
        req=$(cat)
        printf '%s\\n' "$req" >> "$root/requests.ndjson"
        \(body)
        """)
}

/// The requests the fixture bridge received, decoded, in order.
private func requests(_ fixture: Fixture) throws -> [[String: AnyHashable]] {
    let text = try String(contentsOf: fixture.root.appendingPathComponent("requests.ndjson"), encoding: .utf8)
    return try text.split(separator: "\n").map {
        try JSONSerialization.jsonObject(with: Data($0.utf8)) as! [String: AnyHashable]
    }
}

private func collect(_ observation: HostObservation) async -> [HostObserveEvent] {
    var events: [HostObserveEvent] = []
    for await event in observation.events { events.append(event) }
    return events
}

private let runningSnapshot = #"{"run_id":"run-1","conversation_id":"conv-1","cursor":2,"status":"active","state":"streaming","text":"He","future":1}"#

@Suite struct HostBridgeTests {
    @Test func statusSendsOneVersionedRequestInTheCheckoutAndIgnoresUnknownFields() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try bridge(fixture, #"""
            echo '{"version":1,"host":{"instance_id":"i-1","pid":42,"started_at":"2026-12-20T10:00:00Z","durable":true,"workspace":"/w","extra":{"a":1}},"later":true}'
            """#)
        let host = try await HostBridge(executable: tool, checkout: fixture.checkout).status()

        #expect(host.instanceID == "i-1")
        #expect(host.pid == 42)
        #expect(host.durable)
        #expect(host.workspace == "/w")
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        #expect(try requests(fixture) == [["version": 1, "op": "status"]])
    }

    @Test func startContinuesAConversationAndReportsADuplicate() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try bridge(fixture, """
            echo '{"version":1,"run":\(runningSnapshot),"duplicate":true}'
            """)
        let started = try await HostBridge(executable: tool, checkout: fixture.checkout)
            .start(requestID: "req-1", prompt: "-v resume\nnext", conversationID: "conv-1")

        #expect(started.duplicate)
        #expect(started.run.runID == "run-1")
        #expect(started.run.conversationID == "conv-1")
        #expect(started.run.text == "He")
        #expect(try requests(fixture) == [[
            "version": 1, "op": "start", "request_id": "req-1", "prompt": "-v resume\nnext", "conversation_id": "conv-1",
        ]])
    }

    @Test func aNewConversationStartSendsNoConversationID() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try bridge(fixture, """
            [ "$CALLOSUM_DESKTOP_RUNTIME" = 1 ] || exit 1
            echo '{"version":1,"run":\(runningSnapshot)}'
            """)
        let started = try await HostBridge(executable: tool, checkout: fixture.checkout).start(requestID: "req-1", prompt: "hi")
        #expect(!started.duplicate)
        #expect(try requests(fixture) == [["version": 1, "op": "start", "request_id": "req-1", "prompt": "hi"]])
    }

    @Test(arguments: [("unavailable", Int32(1)), ("conversation_busy", 1), ("invalid_request", 1), ("invalid_request", 2)])
    func aRefusalCarriesItsCodeAndMessage(code: String, status: Int32) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try bridge(fixture, """
            echo '{"version":1,"error":{"code":"\(code)","message":"safe message"}}'
            exit \(status)
            """)
        let error = await #expect(throws: HostBridgeError.self) {
            try await HostBridge(executable: tool, checkout: fixture.checkout).start(requestID: "r", prompt: "p")
        }
        #expect(error == .refused(code: HostErrorCode(rawValue: code), message: "safe message"))
        #expect(error?.mayHaveStarted == false)
        #expect(error?.localizedDescription == "safe message")
    }

    @Test func aStartWithoutAReplyMayHaveStartedAndIsNotResent() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try bridge(fixture, "echo 'panic: boom' >&2; exit 1")
        let error = await #expect(throws: HostBridgeError.self) {
            try await HostBridge(executable: tool, checkout: fixture.checkout).start(requestID: "r", prompt: "p")
        }
        #expect(error == .exited(status: 1, stderr: "panic: boom"))
        #expect(error?.mayHaveStarted == true)
        #expect(try requests(fixture).count == 1)
    }

    @Test func anUncertainRefusalMayHaveStarted() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try bridge(fixture, #"""
            echo '{"version":1,"error":{"code":"uncertain","message":"resend with the same request ID"}}'
            exit 1
            """#)
        let error = await #expect(throws: HostBridgeError.self) {
            try await HostBridge(executable: tool, checkout: fixture.checkout).start(requestID: "r", prompt: "p")
        }
        #expect(error == .refused(code: .uncertain, message: "resend with the same request ID"))
        #expect(error?.mayHaveStarted == true)
    }

    @Test func aStartThatTimesOutMayHaveStarted() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try bridge(fixture, "sleep 5")
        let error = await #expect(throws: HostBridgeError.self) {
            try await HostBridge(executable: tool, checkout: fixture.checkout, timeout: .milliseconds(200)).start(requestID: "r", prompt: "p")
        }
        #expect(error == .timedOut)
        #expect(error?.mayHaveStarted == true)
    }

    @Test(arguments: [
        #"{"version":2,"host":{"instance_id":"i","pid":1,"durable":true}}"#,
        #"{"version":1,"runs":[]}"#,
        #"{"version":1,"type":"runs","host":{"instance_id":"i","pid":1,"durable":true}}"#,
        "not json",
    ])
    func anUnexpectedReplyIsAProtocolViolation(reply: String) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try bridge(fixture, "printf '%s\\n' '\(reply)'")
        await #expect {
            try await HostBridge(executable: tool, checkout: fixture.checkout).status()
        } throws: { error in
            if case HostBridgeError.protocolViolation = error { true } else { false }
        }
    }

    @Test func listCancelAndSteerAreTyped() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try bridge(fixture, #"""
            case "$req" in
              *'"op":"list"'*) echo '{"version":1,"runs":[{"run_id":"run-1","cursor":3,"status":"active"}]}' ;;
              *'"op":"cancel"'*) echo '{"version":1,"run":{"run_id":"run-1","cursor":3,"status":"stopping"}}' ;;
              *'"op":"steer"'*) echo '{"version":1,"steering_id":"st-1"}' ;;
            esac
            """#)
        let host = HostBridge(executable: tool, checkout: fixture.checkout)
        #expect(try await host.activeRuns().map(\.runID) == ["run-1"])
        #expect(try await host.cancel("run-1").status == .stopping)
        #expect(try await host.steer("run-1", requestID: "s-1", message: "also tests") == "st-1")
        #expect(try requests(fixture) == [
            ["version": 1, "op": "list"],
            ["version": 1, "op": "cancel", "run_id": "run-1"],
            ["version": 1, "op": "steer", "run_id": "run-1", "request_id": "s-1", "message": "also tests"],
        ])
    }

    @Test func blankInputIsRefusedWithoutLaunching() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try bridge(fixture, "")
        let host = HostBridge(executable: tool, checkout: fixture.checkout)
        await #expect(throws: CommandError.invalidRequest("The message is empty.")) {
            try await host.start(requestID: "r", prompt: " \n")
        }
        await #expect(throws: CommandError.invalidRequest("The steering message is empty.")) {
            try await host.steer("run-1", requestID: "r", message: "")
        }
        #expect(throws: CommandError.invalidRequest("The run ID is empty.")) { try host.observe(" ") }
        #expect(!FileManager.default.fileExists(atPath: fixture.root.appendingPathComponent("requests.ndjson").path))
    }

    @Test func observeStreamsFramesUntilTheOutcome() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try bridge(fixture, #"""
            echo '{"version":1,"frame":{"cursor":2,"snapshot":{"run_id":"run-1","cursor":2,"status":"active","text":"He"}}}'
            echo '{"version":1,"frame":{"cursor":3,"event":{"kind":"text","text":"llo"}}}'
            echo '{"version":1,"frame":{"cursor":4,"event":{"kind":"outcome","result":{"outcome":"completed","elapsed_ms":5}}}}'
            """#)
        let events = await collect(try HostBridge(executable: tool, checkout: fixture.checkout).observe("run-1", after: 1))

        let frames = events.compactMap { if case .frame(let frame) = $0 { frame } else { nil } }
        #expect(events.count == 3)
        #expect(frames.map(\.cursor) == [2, 3, 4])
        #expect(frames[0].snapshot?.text == "He")
        #expect(frames[1].event?.text == "llo")
        #expect(frames[2].isEnd)
        #expect(frames[2].event?.result?.outcome == "completed")
        #expect(try requests(fixture) == [["version": 1, "op": "observe", "run_id": "run-1", "after": 1]])
    }

    @Test func anObservationThatEndsEarlyIsDisconnected() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try bridge(fixture, #"""
            echo '{"version":1,"frame":{"cursor":1,"event":{"kind":"text","text":"a"}}}'
            """#)
        let events = await collect(try HostBridge(executable: tool, checkout: fixture.checkout).observe("run-1"))
        #expect(events.last == .failed(.disconnected))
        #expect(try requests(fixture) == [["version": 1, "op": "observe", "run_id": "run-1"]])
    }

    @Test func anObservationRefusalEndsTheStream() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try bridge(fixture, #"""
            echo '{"version":1,"error":{"code":"unknown_run","message":"no such run"}}'
            exit 1
            """#)
        let events = await collect(try HostBridge(executable: tool, checkout: fixture.checkout).observe("run-1"))
        #expect(events == [.failed(.refused(code: .unknownRun, message: "no such run"))])
    }

    @Test func detachingStopsOnlyTheBridgeAndSendsNoCancel() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let gate = fixture.root.appendingPathComponent("gate").path
        let tool = try bridge(fixture, """
            echo '{"version":1,"frame":{"cursor":1,"event":{"kind":"text","text":"a"}}}'
            while [ ! -f '\(gate)' ]; do sleep 0.02; done
            echo '{"version":1,"frame":{"cursor":2,"event":{"kind":"outcome","result":{"outcome":"completed"}}}}'
            """)
        let observation = try HostBridge(executable: tool, checkout: fixture.checkout).observe("run-1")
        var received: [HostObserveEvent] = []
        for await event in observation.events {
            received.append(event)
            if received.count == 1 { observation.detach() }
        }
        #expect(received.count == 2)
        #expect(received.last == .failed(.disconnected))
        #expect(try requests(fixture).map { $0["op"] } == ["observe"])
    }
}
