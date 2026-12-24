import CallosumKit
import Foundation
import Testing

private func collect(_ followUp: FollowUp, onEvent: (FollowUpEvent) -> Void = { _ in }) async -> [FollowUpEvent] {
    var events: [FollowUpEvent] = []
    for await event in followUp.events {
        events.append(event)
        onEvent(event)
    }
    return events
}

private func answer(_ events: [FollowUpEvent]) -> String {
    events.reduce(into: "") { text, event in
        if case .answer(let chunk) = event { text += chunk }
    }
}

private func nonAnswer(_ events: [FollowUpEvent]) -> [FollowUpEvent] {
    events.filter { if case .answer = $0 { false } else { true } }
}

@Suite struct FollowUpTests {
    @Test(arguments: [false, true])
    func modelChoicesPrecedeThePromptOrResume(resume: Bool) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", "")
        let command = Callosum(executable: tool, checkout: fixture.checkout)
        let choice = TurnModelChoice(upstream: " chatgpt ", model: "gpt-6.2-sol", effort: .high)
        let events = await collect(try resume
            ? command.followUp("conv-a", text: "-v", modelChoice: choice)
            : command.start(text: "-v", modelChoice: choice))

        let positional = resume ? ["resume", "conv-a", "-v"] : ["--", "-v"]
        #expect(events == [.exit(0)])
        #expect(try fixture.arguments(of: "callosum") == ["--upstream", "chatgpt", "--model", "gpt-6.2-sol", "--effort", "high"] + positional)
    }

    @Test func configuredStartUsesOrdinaryPromptAndReportsItsCheckout() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let path = fixture.root.appendingPathComponent("work tree").path
        let tool = try fixture.script("callosum", "echo 'conversation=conv-a run=run-a checkout_b64=\(Data(path.utf8).base64EncodedString())' >&2")
        let events = await collect(try Callosum(executable: tool, checkout: fixture.checkout).start(text: "--help",
            modelChoice: .init(upstream: "up", model: "m", effort: .high),
            options: .init(name: " Feature A ", worktree: true, branch: "topic", revision: "HEAD~1", machine: "local")))
        #expect(try fixture.arguments(of: "callosum") == ["--upstream", "up", "--model", "m", "--effort", "high",
            "--name", "Feature A", "--worktree", "--branch", "topic", "--revision", "HEAD~1", "--machine", "local", "--", "--help"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        guard case .progress(let progress) = events.first else { Issue.record("Missing acceptance"); return }
        #expect(progress.checkout == path)
    }

    @Test func incompleteExplicitMachineDoesNotLaunchInTheDefaultWorkspace() throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", "")
        let command = Callosum(executable: tool, checkout: fixture.checkout)
        #expect(throws: CommandError.self) {
            _ = try command.start(text: "start", options: .init(requiresExplicitMachine: true))
        }
        #expect(!FileManager.default.fileExists(atPath: fixture.root.appendingPathComponent("callosum.log.argv").path))
    }

    @Test func sendsExactlyResumeIDTextWithoutToolFlags() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", "")
        let followUp = try Callosum(executable: tool, checkout: fixture.checkout)
            .followUp("conv-a", text: "hello there")
        let events = await collect(followUp)

        #expect(events == [.exit(0)])
        #expect(try fixture.arguments(of: "callosum") == ["resume", "conv-a", "hello there"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
    }

    @Test(arguments: ["-v", "--allow-native", "--", "-\nmulti-line"])
    func textBeginningWithADashStaysThePrompt(text: String) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", "")
        _ = await collect(try Callosum(executable: tool, checkout: fixture.checkout).followUp("conv-a", text: text))
        // The command's flag parser stops at "resume", so later arguments are positional.
        #expect(try fixture.arguments(of: "callosum") == ["resume", "conv-a", text])
    }

    @Test(arguments: ["", "  \n\t"])
    func rejectsBlankTextWithoutLaunching(text: String) throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", "")
        #expect(throws: CommandError.self) {
            _ = try Callosum(executable: tool, checkout: fixture.checkout).followUp("conv-a", text: text)
        }
        #expect(!FileManager.default.fileExists(atPath: fixture.root.appendingPathComponent("callosum.log.argv").path))
    }

    @Test(arguments: ["hello there", "resume", "read conversations", "-v", "--", "--ephemeral", "-\nmulti-line"])
    func startSendsTheTextAsThePromptAfterDoubleDash(text: String) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", "")
        let events = await collect(try Callosum(executable: tool, checkout: fixture.checkout).start(text: text))

        #expect(events == [.exit(0)])
        // "--" first makes the next argument the prompt, even "resume" or a flag.
        #expect(try fixture.arguments(of: "callosum") == ["--", text])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
    }

    @Test(arguments: ["", "  \n\t"])
    func startRejectsBlankTextWithoutLaunching(text: String) throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", "")
        #expect(throws: CommandError.self) {
            _ = try Callosum(executable: tool, checkout: fixture.checkout).start(text: text)
        }
        #expect(!FileManager.default.fileExists(atPath: fixture.root.appendingPathComponent("callosum.log.argv").path))
    }

    @Test func streamsTheAnswerAndParsesProgressFromStderr() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        // Lines copied from the format strings in cmd/callosum/main.go and history.go.
        let tool = try fixture.script("callosum", """
            cat >&2 <<'EOF'
            callosum: recovered earlier run run-2 in conversation conv-a as interrupted: confirmed 0, unknown 1, not started 0; nothing was resumed
            callosum:   call 1 tool=shell operation op-2 effect=unknown: it may have taken effect; it will not be retried
            conversation=conv-a run=run-5
            follows=run-4
            callosum: earlier run run-2 operation op-2 tool=shell effect=unknown; it may have taken effect, verify before retrying
            run=run-5 request=req-5 initiator=user provider=soma upstream="up-1" model="model-1"
            state=requesting
            request=rq-1 number=1
            state=streaming
            EOF
            printf 'Hel'
            sleep 0.05
            printf 'lo\\n'
            cat >&2 <<'EOF'
            request=rq-1 operation=op-1 tool=write phase=started
            request=rq-1 operation=op-1 tool=write phase=finished outcome=ok elapsed=12ms truncated=false changed="a b.txt"
            an unparsed line
            EOF
            printf 'world'
            sleep 0.05
            echo 'run=run-5 outcome=completed partial=false upstream_outcome=reported elapsed=1.5s ttft=200ms input_tokens=10 output_tokens=5 cache_read=0 cache_write=0 requests=1 calls=1 usage_partial=false finish="stop"' >&2
            """)
        let events = await collect(try Callosum(executable: tool, checkout: fixture.checkout).followUp("conv-a", text: "go"))

        #expect(answer(events) == "Hello\nworld")
        let rest = nonAnswer(events)
        #expect(rest.last == .exit(0))
        let progress = rest.compactMap { if case .progress(let p) = $0 { p } else { nil } }
        #expect(progress.map(\.kind) == [
            .notice, .notice, .accepted, .follows, .notice, .started, .state, .request, .state, .operation, .operation, .summary,
        ])
        #expect(progress[0].line.hasPrefix("callosum: recovered earlier run run-2"))
        #expect(progress[2].fields == ["conversation": "conv-a", "run": "run-5"])
        #expect(progress[3].fields["follows"] == "run-4")
        #expect(progress[5].fields["model"] == "model-1")
        #expect(progress.filter { $0.kind == .state }.map { $0.fields["state"] } == ["requesting", "streaming"])
        #expect(progress[10].fields["changed"] == "a b.txt")
        #expect(progress[11].fields["outcome"] == "completed")
        #expect(progress.compactMap(\.runID) == ["run-5", "run-5", "run-5"])
        #expect(rest.contains(.stderr("an unparsed line")))
    }

    @Test func surfacesANonZeroExit() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", """
            echo 'callosum: set SOMA_URL before running inference' >&2
            exit 2
            """)
        let events = await collect(try Callosum(executable: tool, checkout: fixture.checkout).followUp("conv-a", text: "go"))
        #expect(events.count == 2)
        #expect(events.last == .exit(2))
        guard case .progress(let notice) = events.first else {
            Issue.record("expected a notice, got \(events)")
            return
        }
        #expect(notice.kind == .notice)
        #expect(notice.line == "callosum: set SOMA_URL before running inference")
    }

    @Test func stopInterruptsTheChild() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", """
            sleep 20 &
            child=$!
            trap 'kill $child; echo state=stopping >&2; echo "run=run-5 outcome=cancelled partial=true" >&2; exit 130' INT
            echo 'conversation=conv-a run=run-5' >&2
            printf 'partial'
            wait $child
            """)
        let followUp = try Callosum(executable: tool, checkout: fixture.checkout).followUp("conv-a", text: "go")
        let start = ContinuousClock.now
        let events = await collect(followUp) { event in
            if event == .answer("partial") { followUp.stop() }
        }
        #expect(answer(events) == "partial")
        let rest = nonAnswer(events)
        #expect(rest.last == .exit(130))
        #expect(rest.contains { if case .progress(let p) = $0 { p.kind == .state && p.fields["state"] == "stopping" } else { false } })
        #expect(ContinuousClock.now - start < .seconds(5))
    }
}
