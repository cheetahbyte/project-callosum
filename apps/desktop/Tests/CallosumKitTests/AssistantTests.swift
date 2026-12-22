import CallosumKit
import Foundation
import Testing

@Suite struct AssistantTests {
    @Test func savingAnOriginalAvatarKeepsGeometryAndOmitsIdentityFields() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", "exit 0")
        let json = ##"{"shape":"custom","chosen":true,"name":"Nimbus","body":{"path":"M10 10 L90 10 L90 90 L10 90 Z"},"eyes":{"x":48,"y":45,"spacing":18,"scale":1.1},"material":"glass","color":"#8b5cf6"}"##
        let look = try JSONDecoder().decode(AssistantAvatar.self, from: Data(json.utf8))
        try await Callosum(executable: tool, checkout: fixture.checkout).setAvatar(look, for: "ada-id")
        let args = try fixture.arguments(of: "callosum")
        #expect(Array(args.prefix(4)) == ["assistant", "avatar", "--", "ada-id"])
        try #require(args.count == 5)
        let proposal = try JSONSerialization.jsonObject(with: Data(args[4].utf8)) as? NSDictionary
        let expected = json.replacing(#""shape":"custom","chosen":true,"#, with: "")
        let fields = try JSONSerialization.jsonObject(with: Data(expected.utf8)) as? NSDictionary
        #expect(proposal == fields)
    }

    @Test func listsAssistantsInTheCheckoutWithoutAnyArgumentsBeyondRead() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["assistants"], json: """
            {"version":1,"assistants":[
                {"id":"a1","name":"amy","created":"2026-12-20T10:15:30Z","extra":1},
                {"id":"a2","name":"tester","created":"2026-12-19T07:00:00.5Z"}
            ]}
            """)
        let list = try await Callosum(executable: tool, checkout: fixture.checkout).assistants()

        #expect(try fixture.arguments(of: "callosum") == ["read", "assistants"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        #expect(list.map(\.name) == ["amy", "tester"])
        #expect(list[1].created == Date(timeIntervalSince1970: 1_797_663_600.5))
    }

    @Test func noAssistantsIsEmptyNotAnError() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["assistants"], json: #"{"version":1,"assistants":[]}"#)
        let list = try await Callosum(executable: tool, checkout: fixture.checkout).assistants()
        #expect(list.isEmpty)
    }

    @Test func decodesScopedMemoryResponsibilitiesAndWork() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["assistant", "tester"], json: #"""
            {"version":1,"assistant":{"id":"a2","name":"tester","created":"2026-12-19T07:00:00Z"},
             "memory":[{"id":"m1","text":"likes short\nreports","created":"2026-12-19T07:01:00Z","forgotten":null}],
             "responsibilities":[
               {"id":"r1","workspace":"/work/a","objective":"run the checks","created":"2026-12-19T08:00:00Z","ended":null,
                "memory":[{"id":"m2","text":"","created":"2026-12-19T08:01:00Z","forgotten":"2026-12-19T09:00:00Z"},
                          {"id":"m3","text":"use -race","created":"2026-12-19T08:02:00Z","forgotten":null}],
                "work":[{"id":"w1","triggered":"2026-12-19T10:00:00Z","run_id":"run-1","conversation_id":"conv-1","outcome":"completed","live":false},
                        {"id":"w2","triggered":"2026-12-19T11:00:00Z","run_id":"","conversation_id":"","outcome":"not_accepted","live":false}]},
               {"id":"r2","workspace":"/work/b","objective":"old","created":"2026-12-18T08:00:00Z","ended":"2026-12-18T09:00:00Z",
                "memory":[],"work":[]}
             ]}
            """#)
        let detail = try await Callosum(executable: tool, checkout: fixture.checkout).assistant(named: "tester")

        #expect(try fixture.arguments(of: "callosum") == ["read", "assistant", "tester"])
        #expect(detail.assistant.id == "a2")
        #expect(detail.memory.map(\.text) == ["likes short\nreports"])
        let first = try #require(detail.responsibilities.first)
        #expect(first.isActive && first.workspace == "/work/a")
        #expect(first.memory.map(\.isForgotten) == [true, false])
        #expect(first.memory[0].text.isEmpty)
        #expect(first.work.map(\.acceptedRun) == ["run-1", nil])
        #expect(first.work.map(\.outcome) == ["completed", "not_accepted"])
        #expect(first.work[0].conversationID == "conv-1")
        #expect(detail.responsibilities.map(\.isActive) == [true, false])
    }

    @Test func unknownAssistantSurfacesTheCommandMessage() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", "echo 'callosum: no assistant named \"nobody\"' >&2; exit 1")
        do {
            _ = try await Callosum(executable: tool, checkout: fixture.checkout).assistant(named: "nobody")
            Issue.record("expected a failure")
        } catch let error as CommandError {
            guard case .failed(let status, let stderr) = error else { Issue.record("\(error)"); return }
            #expect(status == 1)
            #expect(stderr.contains("no assistant named"))
        }
    }

    @Test func differentVersionIsReportedNotDecoded() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.readCommand(["assistants"], json: #"{"version":2,"assistants":[]}"#)
        await #expect(throws: ReadError.unsupportedVersion(2)) {
            _ = try await Callosum(executable: tool, checkout: fixture.checkout).assistants()
        }
    }

    @Test func createsAnAssistantByNameEvenWhenItStartsWithADash() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", "")
        try await Callosum(executable: tool, checkout: fixture.checkout).createAssistant(named: "-v")
        #expect(try fixture.arguments(of: "callosum") == ["assistant", "create", "--", "-v"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
    }

    @Test func removesAnAssistantByNameUsingOnlyTheExitStatus() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", "")
        try await Callosum(executable: tool, checkout: fixture.checkout).removeAssistant(named: "-v")
        #expect(try fixture.arguments(of: "callosum") == ["assistant", "remove", "--", "-v"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
    }

    @Test func assignsInTheCheckoutAndStartsNothingElse() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", "")
        try await Callosum(executable: tool, checkout: fixture.checkout).assign(to: "tester", objective: "-run\nthe checks")
        #expect(try fixture.arguments(of: "callosum") == ["assistant", "assign", "--", "tester", "-run\nthe checks"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
    }

    @Test func refusedCreateSurfacesTheMessage() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", "echo 'callosum: an assistant with that name exists' >&2; exit 1")
        do {
            try await Callosum(executable: tool, checkout: fixture.checkout).createAssistant(named: "amy")
            Issue.record("expected a failure")
        } catch {
            #expect(error.localizedDescription.contains("name exists"))
        }
    }

    @Test(arguments: ["", " \n"])
    func blankInputsAreRefusedBeforeLaunching(text: String) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", "")
        let callosum = Callosum(executable: tool, checkout: fixture.checkout)
        await #expect(throws: CommandError.self) { try await callosum.createAssistant(named: text) }
        await #expect(throws: CommandError.self) { try await callosum.removeAssistant(named: text) }
        await #expect(throws: CommandError.self) { try await callosum.assign(to: "tester", objective: text) }
        #expect(throws: CommandError.self) { _ = try callosum.trigger(text) }
        #expect(!FileManager.default.fileExists(atPath: fixture.root.appendingPathComponent("callosum.log.argv").path))
    }

    @Test func triggerRunsExactlyTheResponsibilityInTheCheckoutAndStreams() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", """
            echo 'conversation=c1 run=r1' >&2
            printf 'checked'
            echo 'trigger=t1 responsibility=resp-1 run=r1' >&2
            """)
        let running = try Callosum(executable: tool, checkout: fixture.checkout).trigger("resp-1")
        var events: [FollowUpEvent] = []
        for await event in running.events { events.append(event) }

        #expect(try fixture.arguments(of: "callosum") == ["assistant", "trigger", "resp-1"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        #expect(events.contains(.answer("checked")))
        #expect(events.last == .exit(0))
        // stdout and stderr are separate pipes, so only their own order is fixed.
        let accepted = events.compactMap { event -> CallosumKit.Progress? in
            if case .progress(let progress) = event, progress.kind == .accepted { progress } else { nil }
        }
        #expect(accepted.map { $0.runID } == ["r1"])
    }
}
