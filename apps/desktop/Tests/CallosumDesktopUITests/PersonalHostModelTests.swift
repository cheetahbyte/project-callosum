import CallosumKit
@testable import CallosumDesktopUI
import Foundation
import Testing

@Suite(.timeLimit(.minutes(1))) @MainActor struct PersonalHostModelTests {
    @Test func pairingKeepsTheCredentialForTheNextLaunch() async throws {
        let h = try Harness(paired: [])
        defer { h.fixture.remove() }
        await h.app.refresh().value
        #expect(h.app.personalHosts.hosts.isEmpty)
        #expect(await h.app.personalHosts.pair("invite-box-a"))
        #expect(h.app.personalHosts.hosts.map(\.address) == ["box-a:1"])
        #expect(h.app.personalHosts.hosts.first?.assistants.value?.map(\.name) == ["Ada"])

        let reopened = h.reopen()
        await reopened.refresh().value
        #expect(reopened.personalHosts.hosts.map(\.address) == ["box-a:1"])
        #expect(reopened.personalHosts.hosts.first?.assistants.value?.map(\.id) == ["assistant-1"])
    }

    @Test func refusedInvitationPairsNothingAndSaysWhy() async throws {
        let h = try Harness(paired: [])
        defer { h.fixture.remove() }
        #expect(await h.app.personalHosts.pair("expired") == false)
        #expect(h.app.personalHosts.pairingError?.contains("invitation refused") == true)
        #expect(h.app.personalHosts.pairingError?.contains("revoke") == false, "nothing was enrolled")
        #expect(h.app.personalHosts.hosts.isEmpty)
        #expect(try h.store.addresses().isEmpty)
        #expect(!h.app.personalHosts.isPairing)
    }

    @Test func aCredentialThatCannotBeSavedIsReportedAsEnrolled() async throws {
        let h = try Harness(paired: [])
        defer { h.fixture.remove() }
        h.store.refusesSaving = true
        #expect(await h.app.personalHosts.pair("invite-box-a") == false)
        #expect(h.app.personalHosts.pairingError?.contains("box-a:1 enrolled this Mac") == true)
        #expect(h.app.personalHosts.pairingError?.contains("revoke") == true)
        #expect(h.app.personalHosts.hosts.isEmpty)
    }

    @Test func assistantsWithTheSameIDStayWithTheirOwner() async throws {
        let h = try Harness(paired: ["box-a:1", "box-b:1"])
        defer { h.fixture.remove() }
        await h.app.refresh().value
        let local = try await h.openLocal()
        let a = try await h.open("box-a:1"), b = try await h.open("box-b:1")
        #expect(local !== a)
        #expect(a !== b)
        #expect([local, a, b].map(\.assistant.id) == ["assistant-1", "assistant-1", "assistant-1"])
        #expect([local.host, a.host, b.host] == [nil, "box-a:1", "box-b:1"])

        local.draft = "Quick"
        a.draft = "Quick"
        b.draft = "Unsent"
        let sending = [local.send(), a.send()]
        for task in sending { await task.value }
        #expect(local.transcript.map { $0.saved?.answer } == ["From this Mac"])
        #expect(a.transcript.map { $0.saved?.answer } == ["From box-a"])
        #expect(b.transcript.isEmpty)
        #expect(b.draft == "Unsent")

        await h.app.openHostedChat("assistant-1", on: try h.host("box-a:1")).value
        #expect(h.app.standaloneChat === a)
        #expect(SubagentsTarget.displayed(in: h.app) == nil, "a host’s chat must not show this Mac’s overview")
    }

    @Test func hostedMessagesAreSentVerbatimWithoutFilesOrLocalModelDefaults() async throws {
        let h = try Harness(paired: ["box-a:1"])
        defer { h.fixture.remove() }
        h.app.setAssistantModelChoice(TurnModelChoice(upstream: "local-only", model: "local-model"), for: "assistant-1")
        await h.app.refresh().value
        let chat = try await h.open("box-a:1")
        #expect(chat.composerSkills == nil)
        chat.attachments = [h.fixture.root.appendingPathComponent("local.txt")]
        chat.draft = "/skill review this"
        await chat.send().value
        #expect(try h.lines("box-a/messages") == ["/skill review this"])
    }

    @Test func aLostStreamRecoversTheReplyOnceWithoutResending() async throws {
        let h = try Harness(paired: ["box-a:1"])
        defer { h.fixture.remove() }
        await h.app.refresh().value
        let chat = try await h.open("box-a:1")
        chat.draft = "Long"
        let sending = chat.send()
        await until { chat.reply?.answer == "Partial" }
        try h.touch("box-a/offline")
        try h.touch("box-a/drop")
        await sending.value
        #expect(chat.reply?.isRunning == true, "a lost connection does not end the reply")
        #expect(chat.replyActivity == .waitingForHost)
        #expect(!chat.canSend)
        #expect(chat.transcript.count == 1)

        try h.finish("box-a", answer: "Whole reply")
        try h.remove("box-a/offline")
        await until { chat.reply?.isRunning != true }
        #expect(chat.transcript.map { $0.saved?.answer } == ["Whole reply"])
        #expect(chat.transcript.first?.local == nil)
        #expect(chat.draft.isEmpty)
        #expect(try h.lines("box-a/messages") == ["Long"])
        chat.draft = "Next"
        #expect(chat.canSend)
    }

    @Test func quittingLeavesTheReplyRunningAndReopeningShowsItsResult() async throws {
        let h = try Harness(paired: ["box-a:1"])
        defer { h.fixture.remove() }
        await h.app.refresh().value
        let chat = try await h.open("box-a:1")
        chat.draft = "Long"
        let sending = chat.send()
        await until { chat.reply?.runID != nil }
        h.app.prepareToQuit()
        #expect(!h.exists("box-a/stopped"))

        let reopened = h.reopen()
        await reopened.refresh().value
        let resumed = try await h.open("box-a:1", in: reopened)
        #expect(resumed.reply?.isRunning == true)
        #expect(resumed.transcript.count == 1)
        #expect(!resumed.canSend)
        try h.finish("box-a", answer: "Whole reply")
        await until { resumed.reply?.isRunning != true }
        #expect(resumed.transcript.map { $0.saved?.answer } == ["Whole reply"])
        #expect(try h.lines("box-a/messages") == ["Long"])
        #expect(!h.exists("box-a/stopped"))
        await sending.value
    }

    @Test func stopTargetsOnlyTheSelectedHostsAssistant() async throws {
        let h = try Harness(paired: ["box-a:1", "box-b:1"])
        defer { h.fixture.remove() }
        await h.app.refresh().value
        let a = try await h.open("box-a:1"), b = try await h.open("box-b:1")
        a.draft = "Long"
        b.draft = "Long"
        let sending = [a.send(), b.send()]
        await until { a.reply?.runID != nil && b.reply?.runID != nil }
        a.stop()
        #expect(a.replyActivity == .stopping)
        await sending[0].value
        await until { a.reply?.isRunning != true }
        #expect(a.turns.value?.map(\.outcome) == ["cancelled"])
        #expect(try h.lines("box-a/stopped") == ["assistant-1"])
        #expect(b.reply?.isRunning == true)
        #expect(!h.exists("box-b/stopped"))
        try h.finish("box-b", answer: "Whole reply")
        await sending[1].value
    }

    @Test func aReplyCannotBeStoppedBeforeItsHostAcceptedIt() async throws {
        let h = try Harness(paired: ["box-a:1"])
        defer { h.fixture.remove() }
        await h.app.refresh().value
        let chat = try await h.open("box-a:1")
        chat.draft = "Quick"
        let sending = chat.send()
        #expect(!chat.canStop)
        chat.stop()
        #expect(chat.reply?.stopRequested == false, "the host has nothing to stop yet and would not report it")
        await sending.value
        #expect(!h.exists("box-a/stopped"))
        #expect(chat.transcript.map { $0.saved?.answer } == ["From box-a"])
    }

    @Test func aFailedStopIsReportedAndCanBeRepeated() async throws {
        let h = try Harness(paired: ["box-a:1"])
        defer { h.fixture.remove() }
        await h.app.refresh().value
        let chat = try await h.open("box-a:1")
        chat.draft = "Long"
        let sending = chat.send()
        await until { chat.reply?.runID != nil }
        try h.touch("box-a/offline")
        chat.stop()
        await until { chat.stopFailure != nil }
        #expect(chat.stopFailure?.contains("host unreachable") == true)
        #expect(chat.reply?.isRunning == true)
        #expect(chat.reply?.stopRequested == false)
        try h.remove("box-a/offline")
        chat.stop()
        #expect(chat.stopFailure == nil)
        await sending.value
        await until { chat.reply?.isRunning != true }
        #expect(chat.turns.value?.map(\.outcome) == ["cancelled"])
    }

    @Test func anUnconfirmedMessageKeepsItsRequestWhenSentAgain() async throws {
        let h = try Harness(paired: ["box-a:1"])
        defer { h.fixture.remove() }
        await h.app.refresh().value
        let chat = try await h.open("box-a:1")
        chat.draft = "Refused"
        await chat.send().value
        #expect(chat.draft == "Refused")
        #expect(chat.canSend)
        await chat.send().value
        chat.draft = "Another"
        await chat.send().value
        let requests = try h.lines("box-a/requests")
        #expect(requests.count == 3)
        #expect(requests[0] == requests[1], "the host can only recognize a repeat by its request")
        #expect(requests[1] != requests[2])
    }

    @Test func aMessageThatArrivedUnconfirmedIsNotOfferedAgain() async throws {
        let h = try Harness(paired: ["box-a:1"])
        defer { h.fixture.remove() }
        await h.app.refresh().value
        let chat = try await h.open("box-a:1")
        chat.draft = "Unconfirmed"
        await chat.send().value
        #expect(chat.draft.isEmpty)
        #expect(chat.transcript.map { $0.saved?.answer } == ["Arrived"])
        #expect(chat.transcript.first?.local == nil)
    }

    @Test func anUnreachableHostStaysListedAndLocalChatsKeepWorking() async throws {
        let h = try Harness(paired: ["box-a:1", "box-b:1"])
        defer { h.fixture.remove() }
        try h.touch("box-b/offline")
        await h.app.refresh().value
        let a = try h.host("box-a:1"), b = try h.host("box-b:1")
        guard case .failed = b.assistants else {
            Issue.record("Expected a host never reached to have no assistants")
            return
        }
        #expect(await h.app.openHostedChat("assistant-1", on: b).value == ())
        #expect(h.app.standaloneChat == nil, "the local assistant with that ID must not open instead")

        let chat = try await h.open("box-a:1")
        try h.touch("box-a/offline")
        await h.app.reloadAssistantChats().value
        #expect(a.assistants.value?.map(\.id) == ["assistant-1"])
        #expect(a.failure?.contains("host unreachable") == true)
        chat.draft = "Quick"
        #expect(!chat.canSend)
        await chat.send().value
        #expect(!h.exists("local/messages"))

        let local = try await h.openLocal()
        local.draft = "Quick"
        await local.send().value
        #expect(local.transcript.map { $0.saved?.answer } == ["From this Mac"])

        try h.remove("box-a/offline")
        await h.app.reloadAssistantChats().value
        #expect(a.failure == nil)
        await chat.reload().value
        #expect(chat.draft == "Quick")
        #expect(chat.canSend)
    }

    @Test func removingAHostForgetsItsCredentialAndClosesItsChat() async throws {
        let h = try Harness(paired: ["box-a:1", "box-b:1"])
        defer { h.fixture.remove() }
        await h.app.refresh().value
        _ = try await h.open("box-a:1")
        await h.app.personalHosts.remove("box-b:1")
        #expect(h.app.standaloneChat?.host == "box-a:1")
        await h.app.personalHosts.remove("box-a:1")
        #expect(h.app.standaloneChat == nil)
        #expect(h.app.personalHosts.hosts.isEmpty)
        #expect(try h.store.addresses().isEmpty)
    }

    private func until(_ condition: @MainActor () -> Bool) async {
        let deadline = ContinuousClock.now + .seconds(4)
        while !condition(), ContinuousClock.now < deadline { try? await Task.sleep(for: .milliseconds(10)) }
    }

    private final class MemoryCredentials: HostCredentialStore, @unchecked Sendable {
        private let lock = NSLock()
        private var saved: [String: Data] = [:]
        private var refuses = false
        var refusesSaving: Bool {
            get { lock.withLock { refuses } }
            set { lock.withLock { refuses = newValue } }
        }

        func addresses() throws -> [String] { lock.withLock { saved.keys.sorted() } }
        func credential(for address: String) throws -> Data {
            guard let data = lock.withLock({ saved[address] }) else { throw CommandError.invalidRequest("no credential") }
            return data
        }
        func save(_ enrollment: HostEnrollment) throws {
            if refusesSaving { throw CommandError.invalidRequest("keychain locked") }
            lock.withLock { saved[enrollment.address] = enrollment.data }
        }
        func remove(_ address: String) throws { lock.withLock { saved[address] = nil } }
    }

    @MainActor private struct Harness {
        let fixture: Fixture
        let app: AppModel
        let store = MemoryCredentials()
        private let environment: [String: String]

        init(paired: [String]) throws {
            let f = try Fixture()
            fixture = f
            for name in ["local", "box-a", "box-b"] {
                try FileManager.default.createDirectory(at: f.root.appendingPathComponent(name), withIntermediateDirectories: true)
            }
            for address in paired {
                try store.save(HostEnrollment(data: Data(#"{"token":"secret","address":"\#(address)"}"#.utf8)))
            }
            // Each runtime is a directory. Only the credential on stdin selects a host.
            let bin = try f.script("callosum", #"""
                root='\#(f.root.path)'
                case "$1 $2" in
                'read assistants') dir=local; shift; op=list ;;
                'read project-agent-chats') echo '{"version":1,"agents":[]}'; exit 0 ;;
                'assistant chat'|'assistant chat-show') dir=local; op=${2}; shift 2 ;;
                'device redeem')
                    case "$(/bin/cat)" in
                    invite-*) echo '{"name":"mac","token":"secret","fingerprint":"ab","address":"box-a:1"}'; exit 0 ;;
                    *) echo 'callosum: invitation refused' >&2; exit 1 ;;
                    esac ;;
                'host assistant')
                    [ "$3 $4" = '--credential-file -' ] || exit 8
                    case "$(/bin/cat)" in
                    *'"address":"box-a:1"'*) dir=box-a ;;
                    *'"address":"box-b:1"'*) dir=box-b ;;
                    *) exit 8 ;;
                    esac
                    op=$5; shift 5
                    if [ -f "$root/$dir/offline" ]; then echo 'callosum: host unreachable' >&2; exit 1; fi ;;
                *) exit 2 ;;
                esac
                home="$root/$dir"
                turn() {
                    printf '{"run_id":"run-1","prompt":"%s","steering":[],"outcome":"%s","answer":"%s"}' "$1" "$2" "$3" > "$home/turn.tmp"
                    /bin/mv "$home/turn.tmp" "$home/turn"
                }
                case "$op" in
                list) echo '{"version":1,"assistants":[{"id":"assistant-1","name":"Ada","created":"2026-12-20T10:00:00Z"}]}' ;;
                chat-show)
                    [ "$1" = assistant-1 ] || exit 8
                    printf '{"version":1,"id":"c","turns":['
                    [ ! -f "$home/turn" ] || /bin/cat "$home/turn"
                    printf ']}' ;;
                stop)
                    echo "$1" >> "$home/stopped"
                    turn Long cancelled Partial
                    : > "$home/cancelled" ;;
                chat)
                    if [ "$1" = --request-id ]; then echo "$2" >> "$home/requests"; shift 2; fi
                    if [ $dir = local ]; then while [ "$1" = --upstream ] || [ "$1" = --model ]; do shift 2; done; fi
                    [ $# -eq 2 ] && [ "$1" = assistant-1 ] || exit 8
                    printf '%s\n' "$2" >> "$home/messages"
                    name="$dir"; [ $dir = local ] && name='this Mac'
                    case "$2" in
                    Refused|Another) echo 'callosum: not confirmed' >&2; exit 1 ;;
                    Unconfirmed) turn Unconfirmed completed Arrived; exit 1 ;;
                    Long)
                        turn Long unfinished ''
                        printf 'conversation=c run=run-1\nstate=streaming\n' >&2
                        printf 'Partial'
                        for i in $(/usr/bin/seq 1 800); do
                            [ -d "$root" ] || exit 1
                            [ ! -f "$home/drop" ] || { echo 'callosum: connection lost' >&2; exit 1; }
                            [ ! -f "$home/cancelled" ] || { echo 'run=run-1 outcome=cancelled' >&2; exit 130; }
                            [ ! -f "$home/finished" ] || { echo 'run=run-1 outcome=completed' >&2; exit 0; }
                            /bin/sleep 0.01
                        done
                        exit 1 ;;
                    *)
                        turn "$2" completed "From $name"
                        printf 'conversation=c run=run-1\n' >&2
                        printf 'From %s' "$name"
                        printf 'run=run-1 outcome=completed\n' >&2 ;;
                    esac ;;
                *) exit 8 ;;
                esac
                """#)
            environment = ["PATH": "", "CALLOSUM_BIN": bin.path]
            app = Self.launch(environment, store)
        }

        private static func launch(_ environment: [String: String], _ store: MemoryCredentials) -> AppModel {
            AppModel(defaults: UserDefaults(suiteName: "personal-hosts-\(UUID())")!, environment: environment,
                     hostReconnectDelay: .milliseconds(20), hostCredentials: store)
        }

        func reopen() -> AppModel { Self.launch(environment, store) }

        func host(_ address: String, in app: AppModel? = nil) throws -> PersonalHost {
            try #require((app ?? self.app).personalHosts.hosts.first { $0.address == address })
        }

        func open(_ address: String, in app: AppModel? = nil) async throws -> StandaloneAssistantChat {
            let app = app ?? self.app
            await app.openHostedChat("assistant-1", on: try host(address, in: app)).value
            return try #require(app.standaloneChat)
        }

        func openLocal() async throws -> StandaloneAssistantChat {
            await app.openStandaloneChat("assistant-1").value
            return try #require(app.standaloneChat)
        }

        /// The host completes the long reply, whether or not anyone follows it.
        func finish(_ host: String, answer: String) throws {
            try fixture.write(#"{"run_id":"run-1","prompt":"Long","steering":[],"outcome":"completed","answer":"\#(answer)"}"#,
                              to: "\(host)/turn")
            try touch("\(host)/finished")
        }

        func touch(_ name: String) throws { try fixture.write("", to: name) }
        func remove(_ name: String) throws { try FileManager.default.removeItem(at: fixture.root.appendingPathComponent(name)) }
        func exists(_ name: String) -> Bool { FileManager.default.fileExists(atPath: fixture.root.appendingPathComponent(name).path) }
        func lines(_ name: String) throws -> [String] {
            try String(contentsOf: fixture.root.appendingPathComponent(name), encoding: .utf8).split(separator: "\n").map(String.init)
        }
    }
}
