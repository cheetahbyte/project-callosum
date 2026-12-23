import AppKit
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

    @Test func aHostIsShownByItsNameAndStillFoundByItsAddress() async throws {
        let h = try Harness(paired: ["box-b:1"])
        defer { h.fixture.remove() }
        await h.app.refresh().value
        let hosts = h.app.personalHosts
        #expect(hosts.title(of: "box-b:1") == "box-b:1")
        #expect(await hosts.pair("invite-box-a", named: " Home server "))
        #expect(hosts.title(of: "box-a:1") == "Home server")
        #expect(Topology(h.app).node(.host("box-a:1"))?.title == "Home server")
        #expect(SettingsSidebar(model: h.app).assistants.map(\.host).contains("Home server"))
        #expect(h.app.menuBarTarget("host:box-a:1/assistant-1")?.label == "Ada — Home server", "a saved choice survives naming")
        let chat = try await h.open("box-a:1")
        hosts.rename("box-a:1", to: "Office")
        #expect(h.app.standaloneChat === chat && chat.host == "box-a:1")

        // Two hosts with one name must stay distinguishable.
        hosts.rename("box-b:1", to: "Office ")
        #expect(hosts.title(of: "box-a:1") == "Office (box-a:1)")
        #expect(hosts.title(of: "box-b:1") == "Office (box-b:1)")
        hosts.rename("box-b:1", to: "  ")
        #expect(hosts.title(of: "box-b:1") == "box-b:1")
        #expect(hosts.title(of: "box-a:1") == "Office")
    }

    @Test func aHostKeepsItsNameUntilItIsRemoved() async throws {
        let h = try Harness(paired: [])
        defer { h.fixture.remove() }
        await h.app.refresh().value
        #expect(await h.app.personalHosts.pair("expired", named: "Nobody") == false)
        #expect(h.app.personalHosts.names.isEmpty)
        #expect(await h.app.personalHosts.pair("invite-box-a", named: "Home server"))
        let reopened = h.reopen()
        await reopened.refresh().value
        #expect(reopened.personalHosts.title(of: "box-a:1") == "Home server")
        // Pairing again without a name is not a wish to lose it.
        #expect(await reopened.personalHosts.pair("invite-box-a"))
        #expect(reopened.personalHosts.title(of: "box-a:1") == "Home server")
        await reopened.personalHosts.remove("box-a:1")
        #expect(await reopened.personalHosts.pair("invite-box-a"))
        #expect(reopened.personalHosts.title(of: "box-a:1") == "box-a:1")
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

    @Test func menuBarKeepsItsHostWhenAssistantIDsCollide() async throws {
        let h = try Harness(paired: ["box-a:1", "box-b:1"])
        defer { h.fixture.remove() }
        await h.app.refresh().value
        let chosen = "host:box-b:1/assistant-1"
        let target = try #require(h.app.menuBarTarget(chosen))
        let expected = try await h.open("box-b:1")
        #expect(h.app.menuBarChat(target) === expected)
        _ = try await h.openLocal()
        h.app.openMenuBarChat(target)
        #expect(h.app.standaloneChat === expected)
        await h.app.personalHosts.remove("box-b:1")
        #expect(h.app.menuBarAssistant(chosen) == nil, "Removing a host must not redirect the menu bar to this Mac")
        #expect(h.app.menuBarChat(target) == nil)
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

    @Test func hostedMessagesAreSentVerbatimWithTheirFilesButNoLocalModelDefaults() async throws {
        let h = try Harness(paired: ["box-a:1"])
        defer { h.fixture.remove() }
        h.app.setAssistantModelChoice(TurnModelChoice(upstream: "local-only", model: "local-model"), for: "assistant-1")
        await h.app.refresh().value
        let chat = try await h.open("box-a:1")
        let file = try h.file("my notes.txt", "local bytes")
        let board = NSPasteboard(name: .init("callosum-host-\(UUID().uuidString)"))
        defer { board.releaseGlobally() }
        board.clearContents()
        board.setData(Data("pasted bytes".utf8), forType: .png)
        AttachmentSource.add([file] + AttachmentSource.files(on: board), to: &chat.attachments)
        let sent = chat.attachments
        try #require(sent.count == 2)
        defer { try? FileManager.default.removeItem(at: sent[1].deletingLastPathComponent()) }
        chat.draft = "  review this"
        await chat.send().value
        #expect(try h.lines("box-a/messages") == ["  review this"])
        #expect(try h.lines("box-a/attached") == sent.map(\.path))
        #expect(try h.lines("box-a/received") == ["local bytes", "pasted bytes"])
        #expect(chat.attachments.isEmpty)
        #expect(!h.exists("local/messages"))
    }

    @Test func aRefusedHostedMessageKeepsItsFilesAndItsRequest() async throws {
        let h = try Harness(paired: ["box-a:1"])
        defer { h.fixture.remove() }
        await h.app.refresh().value
        let chat = try await h.open("box-a:1")
        let file = try h.file("a.txt", "a"), other = try h.file("b.txt", "b")
        chat.attachments = [file]
        chat.draft = "Refused"
        await chat.send().value
        #expect(chat.draft == "Refused")
        #expect(chat.attachments == [file])
        await chat.send().value
        #expect(chat.attachments == [file])
        chat.attachments = [file, other]
        await chat.send().value
        #expect(chat.attachments == [file, other])
        #expect(try h.lines("box-a/attached") == [file, file, file, other].map(\.path), "every attempt carries its files")
        let requests = try h.lines("box-a/requests")
        try #require(requests.count == 3)
        #expect(requests[0] == requests[1])
        #expect(requests[1] != requests[2], "other files make another message")
        #expect(!h.exists("local/messages"), "nothing falls back to this Mac")
    }

    @Test func filesThatArrivedUnconfirmedAreNotOfferedAgain() async throws {
        let h = try Harness(paired: ["box-a:1"])
        defer { h.fixture.remove() }
        await h.app.refresh().value
        let chat = try await h.open("box-a:1")
        chat.attachments = [try h.file("a.txt", "a")]
        chat.draft = "Unconfirmed"
        await chat.send().value
        #expect(chat.draft.isEmpty)
        #expect(chat.attachments.isEmpty)
        #expect(chat.transcript.map { $0.saved?.answer } == ["Arrived"])
    }

    @Test func aSavedMessageWithoutTheFilesIsNotTheUnconfirmedOne() async throws {
        let h = try Harness(paired: ["box-a:1"])
        defer { h.fixture.remove() }
        await h.app.refresh().value
        let chat = try await h.open("box-a:1")
        let file = try h.file("a.txt", "a")
        chat.attachments = [file]
        chat.draft = "Refused"
        await chat.send().value
        // Another client sent the same words alone.
        try h.save(#"{"run_id":"run-2","prompt":"Refused","steering":[],"outcome":"completed","answer":"Hm"}"#, on: "box-a")
        await chat.reload().value
        #expect(chat.draft == "Refused")
        #expect(chat.attachments == [file])
    }

    @Test func aHostsFileIsFetchedByRunAndIndexNeverFromItsPath() async throws {
        let h = try Harness(paired: ["box-a:1"])
        defer { h.fixture.remove() }
        let decoy = try h.file("decoy.txt", "this Mac's own file")
        try h.saveFiles([("../../evil.txt", decoy.path, 11), ("shot.png", decoy.path, 5)], on: "box-a")
        try h.fixture.write("first bytes", to: "box-a/file-0")
        try h.fixture.write("image", to: "box-a/file-1")
        await h.app.refresh().value
        let chat = try await h.open("box-a:1")
        let files = SentAttachment.of(saved: chat.turns.value?.first, hosted: chat.hostedFiles)
        try #require(files.count == 2)
        #expect(!h.exists("box-a/fetched"), "opening a chat downloads nothing by itself")
        #expect(files.allSatisfy { $0.url != decoy })

        async let one = files[0].local(), again = files[0].local()
        let urls = try await [one, again]
        #expect(try String(contentsOf: urls[0], encoding: .utf8) == "first bytes")
        #expect(urls[0] == urls[1])
        _ = try await files[0].local()
        #expect(try h.lines("box-a/fetched") == ["assistant-1 run-1 0"], "a fetched file is reused")
        #expect(try String(contentsOf: await files[1].local(), encoding: .utf8) == "image")
        #expect(try h.lines("box-a/fetched").last == "assistant-1 run-1 1")

        let folder = files[0].url.deletingLastPathComponent()
        #expect(files[0].url.pathExtension == "txt")
        #expect(try FileManager.default.contentsOfDirectory(atPath: folder.path) == [files[0].url.lastPathComponent],
                "a name from the host cannot leave its folder")
        #expect(try h.permissions(folder) == 0o700)
        #expect(try h.permissions(files[0].url) == 0o600)

        h.app.prepareToQuit()
        #expect(!FileManager.default.fileExists(atPath: files[0].url.path))
        #expect(!FileManager.default.fileExists(atPath: files[1].url.path))
    }

    @Test func aFileThatCouldNotBeFetchedWholeIsReportedAndCanBeRetried() async throws {
        let h = try Harness(paired: ["box-a:1"])
        defer { h.fixture.remove() }
        try h.saveFiles([("a.txt", "/remote/a.txt", 5)], on: "box-a")
        await h.app.refresh().value
        let chat = try await h.open("box-a:1")
        defer { chat.stopAll() }
        let files = SentAttachment.of(saved: chat.turns.value?.first, hosted: chat.hostedFiles)
        let file = try #require(files.first)
        await #expect(throws: CommandError.self) { try await file.local() }
        try h.fixture.write("cut", to: "box-a/file-0")
        await #expect(throws: CommandError.self) { try await file.local() }
        #expect(!FileManager.default.fileExists(atPath: file.url.path))
        try h.fixture.write("whole", to: "box-a/file-0")
        #expect(try String(contentsOf: await file.local(), encoding: .utf8) == "whole")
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
        /// Kept across launches, like the credentials.
        private let defaults = UserDefaults(suiteName: "personal-hosts-\(UUID())")!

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
                    printf '{"run_id":"run-1","prompt":"%s","attachments":[%s],"steering":[],"outcome":"%s","answer":"%s"}' "$1" "$saved" "$2" "$3" > "$home/turn.tmp"
                    /bin/mv "$home/turn.tmp" "$home/turn"
                }
                saved=''
                case "$op" in
                attachment)
                    [ $# -eq 3 ] || exit 8
                    echo "$*" >> "$home/fetched"
                    [ -f "$home/file-$3" ] || { echo 'callosum: file is missing' >&2; exit 1; }
                    /bin/cat "$home/file-$3" ;;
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
                    while [ "$1" = --attach ]; do
                        echo "$2" >> "$home/attached"
                        { /bin/cat "$2" || exit 1; echo; } >> "$home/received"
                        saved="$saved${saved:+,}"'{"name":"f","mime":"text/plain","size":1,"path":"/remote/f","image":false}'
                        shift 2
                    done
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
            app = Self.launch(environment, store, defaults)
        }

        private static func launch(_ environment: [String: String], _ store: MemoryCredentials, _ defaults: UserDefaults) -> AppModel {
            AppModel(defaults: defaults, environment: environment,
                     hostReconnectDelay: .milliseconds(20), hostCredentials: store)
        }

        func reopen() -> AppModel { Self.launch(environment, store, defaults) }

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

        /// The host's saved chat.
        func save(_ turn: String, on host: String) throws { try fixture.write(turn, to: "\(host)/turn") }

        func saveFiles(_ files: [(name: String, path: String, size: Int)], on host: String) throws {
            let list = files.map { #"{"name":"\#($0.name)","mime":"text/plain","size":\#($0.size),"path":"\#($0.path)","image":false}"# }
            try save(#"{"run_id":"run-1","prompt":"Look","attachments":[\#(list.joined(separator: ","))],"steering":[],"outcome":"completed","answer":"ok"}"#, on: host)
        }

        /// A file of this Mac.
        func file(_ name: String, _ text: String) throws -> URL {
            try fixture.write(text, to: name)
            return fixture.root.appendingPathComponent(name)
        }

        func permissions(_ url: URL) throws -> Int? {
            try FileManager.default.attributesOfItem(atPath: url.path)[.posixPermissions] as? Int
        }

        func touch(_ name: String) throws { try fixture.write("", to: name) }
        func remove(_ name: String) throws { try FileManager.default.removeItem(at: fixture.root.appendingPathComponent(name)) }
        func exists(_ name: String) -> Bool { FileManager.default.fileExists(atPath: fixture.root.appendingPathComponent(name).path) }
        func lines(_ name: String) throws -> [String] {
            try String(contentsOf: fixture.root.appendingPathComponent(name), encoding: .utf8).split(separator: "\n").map(String.init)
        }
    }
}

extension PersonalHostModelTests {
    @Test func skippingSomaMakesNoRequests() throws {
        let authority = ApprovalAuthority(), command = ApprovalCommand()
        let flow = try #require(approval(authority, command))
        flow.skip()
        #expect(flow.phase == .dismissed)
        #expect(command.calls.isEmpty)
        #expect(authority.approvals.isEmpty)
    }

    @Test func explicitSomaApprovalSendsTheVerifiedGrantOnce() async throws {
        let authority = ApprovalAuthority(), command = ApprovalCommand()
        let flow = try #require(approval(authority, command))
        await flow.start()
        #expect(flow.phase == .confirm)
        #expect(authority.approvals.isEmpty)
        await flow.approve()
        await flow.approve()
        #expect(flow.phase == .connected)
        #expect(authority.approvals == [try command.grant()])
        #expect(authority.approvedSettings == authority.settings)
        #expect(authority.approvedHost == "box-a:1")
        #expect(command.calls == ["enroll \(ApprovalAuthority.key) 0", "status", "status"])
    }

    @Test func refusesMismatchedSomaKey() async throws {
        let authority = ApprovalAuthority(), command = ApprovalCommand()
        command.returnedKey = "sha256:" + String(repeating: "b", count: 64)
        let flow = try #require(approval(authority, command))
        await flow.start()
        #expect(flow.phase == .failed("The host’s Soma key does not match the invitation."))
        await flow.approve()
        #expect(authority.approvals.isEmpty)
        #expect(command.calls.last == "cancel attempt")
    }

    @Test func refusesAnIssuerSuggestedByTheHost() async throws {
        let authority = ApprovalAuthority(), command = ApprovalCommand()
        command.issuer = "https://different.example/soma"
        let flow = try #require(approval(authority, command))
        await flow.start()
        #expect(flow.phase == .failed("The host’s pending enrollment does not match the trusted Soma issuer and key."))
        #expect(authority.approvals.isEmpty)
    }

    @Test func reportsSomaAccountMismatch() async throws {
        let authority = ApprovalAuthority(), command = ApprovalCommand()
        command.user = "another-account"
        let flow = try #require(approval(authority, command))
        await flow.start()
        await flow.approve()
        #expect(flow.phase == .failed("Soma account mismatch: this host is not connected as trusted. Check Connected Apps."))
    }

    @Test func cancellingSomaCancelsTheAttemptWithoutApproving() async throws {
        let authority = ApprovalAuthority(), command = ApprovalCommand()
        let flow = try #require(approval(authority, command))
        await flow.start()
        await flow.cancel()
        await flow.approve()
        #expect(flow.phase == .dismissed)
        #expect(command.calls.last == "cancel attempt")
        #expect(authority.approvals.isEmpty)
    }

    @Test func oldPeersAndUnavailableAuthoritiesUseOrdinarySoma() async throws {
        let authority = ApprovalAuthority(), command = ApprovalCommand()
        authority.savedKey = nil
        #expect(approval(authority, command) == nil)
        authority.savedKey = ApprovalAuthority.key
        authority.unavailableReason = "Not signed"
        #expect(approval(authority, command) == nil)
        #expect(command.calls.isEmpty)
        authority.unavailableReason = nil
        command.exitStatus = 3
        let flow = try #require(approval(authority, command))
        await flow.start()
        #expect(flow.phase == .ordinary)
        #expect(command.calls == ["enroll \(ApprovalAuthority.key) 0"])
        #expect(authority.approvals.isEmpty)
    }

    private func approval(_ authority: ApprovalAuthority, _ command: ApprovalCommand) -> HostSomaApproval? {
        HostSomaApproval.offer(authority: authority, command: command, title: "Editable name", address: "box-a:1",
                               credential: Data("pinned".utf8), retryDelay: .zero)
    }
}

@MainActor private final class ApprovalAuthority: SomaAuthority {
    static let key = "sha256:" + String(repeating: "a", count: 64)
    var unavailableReason: String?
    var savedKey: String? = key
    var approvals: [SomaEnrollment] = []
    var approvedSettings: SomaAuthoritySettings?
    var approvedHost: String?
    let settings: SomaAuthoritySettings? = .init(issuer: URL(string: "https://direct.example/soma")!,
                                                 browser: URL(string: "https://browser.example")!, user: "trusted", registrationID: "authority")

    func saveCommitment(_ thumbprint: String?, address: String, credential: Data) throws { savedKey = thumbprint }
    func commitment(address: String, credential: Data) -> String? {
        address == "box-a:1" && credential == Data("pinned".utf8) ? savedKey : nil
    }
    func approve(_ enrollment: SomaEnrollment, for settings: SomaAuthoritySettings, hostTitle: String, address: String) async throws {
        approvals.append(enrollment)
        approvedSettings = settings
        approvedHost = address
    }
}

@MainActor private final class ApprovalCommand: HostSomaEnrollmentCommand {
    var calls: [String] = []
    var exitStatus: Int32?
    var returnedKey = ApprovalAuthority.key
    var user = "trusted"
    var issuer = "https://direct.example/soma"
    let expiry = Date().addingTimeInterval(60).ISO8601Format()

    func grant() throws -> SomaEnrollment {
        let data = Data("""
        {"id":"attempt","approval_id":"approval","thumbprint":"\(returnedKey)","expires_at":"\(expiry)","credential_expires_at":0}
        """.utf8)
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .iso8601
        return try decoder.decode(SomaEnrollment.self, from: data)
    }

    func enrollSoma(thumbprint: String, expiresAt: Int64) async throws -> SomaEnrollment {
        calls.append("enroll \(thumbprint) \(expiresAt)")
        if let exitStatus { throw CommandError.failed(status: exitStatus, stderr: "unsupported") }
        return try grant()
    }

    func soma() async throws -> SomaStatus {
        let completed = calls.contains("status")
        calls.append("status")
        return try status(state: completed ? "ready" : "missing", flow: completed ? "connected" : "pending")
    }

    func cancelSomaSignIn(id: String) async throws -> SomaStatus {
        calls.append("cancel \(id)")
        return try status(state: "missing", flow: "cancelled")
    }

    private func status(state: String, flow: String) throws -> SomaStatus {
        try JSONDecoder().decode(SomaStatus.self, from: Data("""
        {"source":"connection","state":"\(state)","endpoint":"\(issuer)","user":"\(user)",
        "sign_in":{"id":"attempt","mode":"delegated","thumbprint":"\(returnedKey)","state":"\(flow)","endpoint":"\(issuer)"}}
        """.utf8))
    }
}
