import CallosumKit
import Foundation
import Testing

@Suite struct ProcessRunnerTests {
    @Test func passesArgumentsWithoutAShellAndRunsInTheDirectory() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("tool", """
            printf 'out'
            printf 'err\\n' >&2
            exit 3
            """)
        let args = ["two words", "$HOME", "line\nbreak", "-x", "'quoted'"]
        let output = try await ProcessRunner.run(tool, arguments: args, in: fixture.checkout)

        #expect(output.status == 3)
        #expect(output.stdoutText == "out")
        #expect(output.stderrText == "err\n")
        #expect(try fixture.arguments(of: "tool") == args)
        #expect(try fixture.directory(of: "tool") == fixture.checkout.path)
    }

    @Test func inheritsTheEnvironmentUnchanged() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("tool", #"printf '%s' "$PATH""#)
        let output = try await ProcessRunner.run(tool, arguments: [], in: fixture.checkout)
        #expect(output.stdoutText == ProcessInfo.processInfo.environment["PATH"])
    }

    @Test func launchFailureNamesThePath() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let missing = fixture.root.appendingPathComponent("no-such-tool")
        do {
            _ = try await ProcessRunner.run(missing, arguments: [], in: fixture.checkout)
            Issue.record("expected a launch failure")
        } catch let error as CommandError {
            guard case .launchFailed(let path, _) = error else {
                Issue.record("unexpected \(error)")
                return
            }
            #expect(path == missing.path)
            #expect(error.localizedDescription.contains(missing.path))
        }
    }

    @Test func timesOutAndStopsTheChild() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("tool", "exec sleep 20")
        let start = ContinuousClock.now
        await #expect(throws: CommandError.timedOut(path: tool.path, after: .milliseconds(200))) {
            _ = try await ProcessRunner.run(tool, arguments: [], in: fixture.checkout, timeout: .milliseconds(200))
        }
        #expect(ContinuousClock.now - start < .seconds(5))
    }

    @Test func boundsCapturedOutput() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("tool", """
            i=0
            while [ $i -lt 200 ]; do printf '0123456789'; printf 'abcdefghij' >&2; i=$((i+1)); done
            """)
        let output = try await ProcessRunner.run(tool, arguments: [], in: fixture.checkout, limit: 100)
        #expect(output.status == 0)
        #expect(output.stdout.count == 100)
        #expect(output.stdoutTruncated)
        #expect(output.stderr.count == 100)
        #expect(output.stderrTruncated)
    }

    @Test func streamsStdoutChunksAndStderrLinesInOrderThenTheExit() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("tool", """
            printf 'one\\n'; sleep 0.05
            printf 'first line\\nsecond ' >&2; sleep 0.05
            printf 'two'; sleep 0.05
            printf 'half\\n' >&2; sleep 0.05
            printf 'no newline' >&2
            exit 4
            """)
        let process = try ProcessRunner.stream(tool, arguments: ["a"], in: fixture.checkout)
        var events: [ProcessEvent] = []
        for await event in process.events { events.append(event) }

        var stdout = ""
        var rest: [ProcessEvent] = []
        for event in events {
            if case .stdout(let text) = event { stdout += text } else { rest.append(event) }
        }
        #expect(stdout == "one\ntwo")
        #expect(rest == [.stderr("first line"), .stderr("second half"), .stderr("no newline"), .exit(4)])
        #expect(try fixture.directory(of: "tool") == fixture.checkout.path)
    }

    @Test func interruptSendsSIGINT() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("tool", """
            sleep 20 &
            child=$!
            trap 'kill $child; echo interrupted >&2; exit 130' INT
            echo ready
            wait $child
            """)
        let process = try ProcessRunner.stream(tool, arguments: [], in: fixture.checkout)
        let start = ContinuousClock.now
        var events: [ProcessEvent] = []
        for await event in process.events {
            events.append(event)
            if event == .stdout("ready\n") { process.interrupt() }
        }
        #expect(events == [.stdout("ready\n"), .stderr("interrupted"), .exit(130)])
        #expect(ContinuousClock.now - start < .seconds(5))
    }

    @Test func interruptEscalatesToTerminateAfterTheGracePeriod() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("tool", """
            trap '' INT
            echo ready
            exec sleep 20
            """)
        let process = try ProcessRunner.stream(tool, arguments: [], in: fixture.checkout)
        var last: ProcessEvent?
        for await event in process.events {
            last = event
            if event == .stdout("ready\n") { process.interrupt(grace: .milliseconds(200)) }
        }
        #expect(last == .exit(128 + SIGTERM))
    }

    @Test func streamLaunchFailureNamesThePath() throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let missing = fixture.root.appendingPathComponent("absent")
        #expect(throws: CommandError.self) {
            _ = try ProcessRunner.stream(missing, arguments: [], in: fixture.checkout)
        }
    }
}
