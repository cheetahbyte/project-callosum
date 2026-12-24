import CallosumKit
@testable import CallosumDesktopUI
import Foundation
import Testing

@Suite(.timeLimit(.minutes(1))) @MainActor struct PersonalHostChatTests {
    @Test func aMessageCarriesTheChosenModelAndSkillToItsHost() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        let chat = try await h.chat()
        #expect(try await chat.models().models.map(\.id) == ["host-model"])
        #expect(try await #require(chat.composerSkills).load().map(\.name) == ["review"])
        chat.modelChoice = .init(upstream: "up", model: "host-model", effort: .high)
        chat.draft = "/skill review   Check this"
        await chat.send().value
        #expect(Array(try h.chatCalls()[0].dropFirst(2)) == ["--upstream", "up", "--model", "host-model", "--effort", "high",
                                                           "--skill", "review", "assistant-1", "Check this"])
        #expect(chat.draft.isEmpty)
        #expect(chat.transcript.map { $0.saved?.answer } == ["Reply"])
        #expect(!h.exists("local"), "nothing runs on this Mac")
    }

    @Test func aRefusedSkillMessageKeepsItsDraftAndRepeatsOnlyTheSameRequest() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        let chat = try await h.chat()
        try h.touch("refuse")
        let original = "/skill review Check this"
        chat.draft = original
        await chat.send().value
        #expect(chat.draft == original)
        #expect(chat.failureDetail?.contains("refused") == true)
        await chat.send().value
        chat.modelChoice = .init(upstream: "up", model: "host-model")
        await chat.send().value
        chat.draft = "/skill other Check this"
        await chat.send().value
        chat.draft = "Check this"
        await chat.send().value
        let requests = try h.chatCalls().map { $0[1] }
        try #require(requests.count == 5)
        #expect(requests[0] == requests[1])
        #expect(Set(requests).count == 4, "another model or skill makes another message")
        #expect(!h.exists("local"))
    }

    @Test func aSkillMessageThatArrivedUnconfirmedIsNotOfferedAgain() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        let chat = try await h.chat()
        try h.touch("lose")
        chat.draft = "/skill review Check this"
        await chat.send().value
        #expect(chat.draft.isEmpty)
        #expect(chat.transcript.map { $0.saved?.answer } == ["Reply"])
        #expect(chat.transcript.first?.local == nil)
    }

    @Test func projectWorkOpensFromItsHostAndAFailureStaysThere() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        try h.saveWork()
        try h.touch("offline-work")
        let chat = try await h.chat()
        let work = try #require(chat.work(for: "run-1").first)
        await chat.openProjectWork(work).value
        guard case .failed(let reason)? = chat.projectResult?.turns else {
            Issue.record("Expected the failure to be shown")
            return
        }
        #expect(reason.contains("host unreachable"))
        #expect(h.app.standaloneChat === chat)
        #expect(h.app.selectedCheckout == nil, "the host's path is not a checkout of this Mac")

        try h.remove("offline-work")
        await chat.openProjectWork(work).value
        #expect(chat.projectResult?.turns.value?.map(\.answer) == ["Project done"])
        #expect(try h.lines("work-reads") == ["assistant-1 work-1", "assistant-1 work-1"])
        chat.closeProjectWork()
        #expect(chat.projectResult == nil)
        #expect(!h.exists("local"))
    }

    @Test func aClosedProjectResultDoesNotReturnWhenItsReadEnds() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        try h.saveWork()
        let chat = try await h.chat()
        let reading = chat.openProjectWork(try #require(chat.work(for: "run-1").first))
        chat.closeProjectWork()
        await reading.value
        #expect(chat.projectResult == nil)
    }

    @Test func anAvatarIsAppliedOnItsHostAndShown() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        let chat = try await h.chat()
        let target = AvatarChat(chat: chat, app: h.app)
        let look = AssistantAvatar(shape: "mug", material: "matte", color: "#112233")
        try h.touch("offline")
        #expect(await target.apply(look)?.contains("host unreachable") == true)
        #expect(target.current != look)
        try h.remove("offline")
        #expect(await target.apply(look) == nil)
        #expect(target.current == look)
        #expect(chat.assistant.avatar == look)
        #expect(h.app.personalHosts.hosts.first?.assistants.value?.first?.avatar == look, "the host's listing has it too")
        #expect(!h.exists("local"), "the assistant of this Mac with the same ID keeps its look")
    }

    @Test func aPastedDefinitionIsAppliedToTheChatsAssistantAndReadBack() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        let bear = try bearDefinition()
        let look = try #require(AssistantAvatar.proposal(bear))
        // What the runtime lists after saving it.
        let listed = bear.replacing(#""version": 2,"#, with: ##""version": 2, "shape": "custom", "chosen": true, "material": "soft", "color": "#a8693f","##)
        try Data(listed.utf8).write(to: h.fixture.root.appendingPathComponent("listed"))
        let chat = try await h.chat()
        let target = AvatarChat(chat: chat, app: h.app)
        #expect(await target.apply(look) == nil)
        #expect(target.current == look)
        #expect(h.app.personalHosts.hosts.first?.assistants.value?.first?.avatar == look)
        #expect(!h.exists("local"))
    }

    @Test func aChatOfARemovedHostSendsNothingMore() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        try h.saveWork()
        let chat = try await h.chat()
        let host = try #require(h.app.personalHosts.hosts.first)
        let target = AvatarChat(chat: chat, app: h.app)
        let work = try #require(chat.work(for: "run-1").first)
        try h.touch("hold")
        let reading = chat.openProjectWork(work)
        let deadline = ContinuousClock.now + .seconds(4)
        while try h.lines("calls").last != "assistant project-turns", ContinuousClock.now < deadline {
            try await Task.sleep(for: .milliseconds(10))
        }
        #expect(try h.lines("calls").last == "assistant project-turns", "the read is in flight when its host goes")
        await h.app.personalHosts.remove("box:1")
        try h.remove("hold")
        await reading.value
        #expect(chat.projectResult == nil)
        let calls = try h.lines("calls")

        chat.draft = "Hello"
        #expect(host.assistants.value != nil, "the last listing alone does not make the owner current")
        #expect(!chat.canSend)
        await chat.send().value
        await chat.reload().value
        await chat.openProjectWork(work).value
        await #expect(throws: (any Error).self) { try await chat.models() }
        #expect(chat.composerSkills == nil)
        #expect(await target.apply(.init(shape: "mug", material: "matte", color: "#112233")) != nil)
        #expect(try h.lines("calls") == calls)
        #expect(chat.projectResult == nil)
    }

    private final class Credentials: HostCredentialStore, @unchecked Sendable {
        private let lock = NSLock()
        private var paired = true
        func addresses() throws -> [String] { lock.withLock { paired ? ["box:1"] : [] } }
        func credential(for address: String) throws -> Data { Data(#"{"token":"secret","address":"box:1"}"#.utf8) }
        func save(_ enrollment: HostEnrollment) throws {}
        func remove(_ address: String) throws { lock.withLock { paired = false } }
    }

    /// One paired host whose state is files in the fixture root. `local` appears
    /// if this Mac's own assistant is ever changed or sent anything.
    @MainActor private struct Harness {
        let fixture: Fixture
        let app: AppModel

        init() throws {
            let f = try Fixture()
            fixture = f
            let bin = try f.script("callosum", #"""
                root='\#(f.root.path)'
                case "$1 $2" in
                'read assistants') echo '{"version":1,"assistants":[{"id":"assistant-1","name":"Ada","created":"2026-12-20T10:00:00Z"}]}'; exit 0 ;;
                'read project-agent-chats') echo '{"version":1,"agents":[]}'; exit 0 ;;
                'assistant '*) : > "$root/local"; exit 2 ;;
                'host assistant'|'host soma') ;;
                *) exit 2 ;;
                esac
                [ "$3 $4" = '--credential-file -' ] || exit 8
                input=$(/bin/cat)
                case "$input" in *'"token":"secret"'*) ;; *) exit 8 ;; esac
                kind=$2; op=$5; shift 5
                echo "$kind $op" >> "$root/calls"
                if [ -f "$root/offline" ]; then echo 'callosum: host unreachable' >&2; exit 1; fi
                case "$kind $op" in
                'soma models') echo '{"version":1,"upstreams":["up"],"models":[{"upstream":"up","id":"host-model","efforts":["high"]}],"failures":[]}' ;;
                'assistant list')
                    look=''
                    [ ! -f "$root/avatar" ] || look=',"avatar":{"shape":"mug","material":"matte","color":"#112233","chosen":true}'
                    [ ! -f "$root/avatar" ] || [ ! -f "$root/listed" ] || look=",\"avatar\":$(/bin/cat "$root/listed")"
                    printf '{"version":1,"assistants":[{"id":"assistant-1","name":"Ada","created":"2026-12-20T10:00:00Z"%s}]}' "$look" ;;
                'assistant manage')
                    case "$input" in *'"id":"assistant-1"'*) ;; *) exit 8 ;; esac
                    case "$input" in *'"mug"'*|*'"version":2'*) : > "$root/avatar"; echo '{}' ;; *) exit 8 ;; esac ;;
                'assistant skills') echo '{"version":1,"skills":[{"name":"review","source":"user","description":"Review"}]}' ;;
                'assistant chat-show')
                    printf '{"version":1,"id":"c","turns":['
                    [ ! -f "$root/turn" ] || /bin/cat "$root/turn"
                    printf ']}' ;;
                'assistant project-turns')
                    while [ -f "$root/hold" ]; do /bin/sleep 0.01; done
                    echo "$*" >> "$root/work-reads"
                    if [ -f "$root/offline-work" ]; then echo 'callosum: host unreachable' >&2; exit 1; fi
                    echo '{"version":1,"id":"p","turns":[{"run_id":"work-1","prompt":"Do it","steering":[],"outcome":"completed","answer":"Project done"}]}' ;;
                'assistant chat')
                    for arg in "$@"; do printf '%s|' "$arg"; done >> "$root/chats"
                    echo >> "$root/chats"
                    [ ! -f "$root/refuse" ] || { echo 'callosum: refused' >&2; exit 1; }
                    for last in "$@"; do :; done
                    printf '{"run_id":"run-1","prompt":"%s","steering":[],"outcome":"completed","answer":"Reply"}' "$last" > "$root/turn"
                    [ ! -f "$root/lose" ] || exit 1
                    printf 'conversation=c run=run-1\n' >&2
                    printf Reply
                    printf 'run=run-1 outcome=completed\n' >&2 ;;
                *) exit 8 ;;
                esac
                """#)
            app = AppModel(defaults: UserDefaults(suiteName: "personal-host-chat-\(UUID())")!,
                           environment: ["PATH": "", "CALLOSUM_BIN": bin.path],
                           hostReconnectDelay: .milliseconds(20), hostCredentials: Credentials())
        }

        func chat() async throws -> StandaloneAssistantChat {
            await app.refresh().value
            await app.openHostedChat("assistant-1", on: try #require(app.personalHosts.hosts.first)).value
            return try #require(app.standaloneChat)
        }

        /// A finished turn that started work in a project on the host.
        func saveWork() throws {
            try fixture.write(#"{"run_id":"run-1","prompt":"Go","steering":[],"outcome":"completed","answer":"ok","project_work":[{"project_id":"p","project_name":"Site","workspace":"/remote/site","conversation_id":"pc","run_id":"work-1","outcome":"completed"}]}"#, to: "turn")
        }

        func touch(_ name: String) throws { try fixture.write("", to: name) }
        func remove(_ name: String) throws { try FileManager.default.removeItem(at: fixture.root.appendingPathComponent(name)) }
        func exists(_ name: String) -> Bool { FileManager.default.fileExists(atPath: fixture.root.appendingPathComponent(name).path) }
        func lines(_ name: String) throws -> [String] {
            try String(contentsOf: fixture.root.appendingPathComponent(name), encoding: .utf8).split(separator: "\n").map(String.init)
        }
        func chatCalls() throws -> [[String]] { try lines("chats").map { $0.split(separator: "|").map(String.init) } }
    }
}
