import CallosumKit
@testable import CallosumDesktopUI
import Foundation
import Testing

@Suite @MainActor struct StandaloneAssistantChatTests {
    @Test func streamsBeforeExitAndReplacesThePreviewWithSavedText() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.app.refresh().value
        await h.app.openStandaloneChat("assistant-ada").value
        let chat = try #require(h.app.standaloneChat)
        chat.draft = "Stream"
        let sending = chat.send()
        for (prefix, gate) in [("An", "next"), ("Answer", "release")] {
            let deadline = ContinuousClock.now + .seconds(3)
            while chat.transcript.last?.assistantAnswer != prefix, ContinuousClock.now < deadline {
                try await Task.sleep(for: .milliseconds(10))
            }
            #expect(chat.reply?.isRunning == true)
            #expect(chat.transcript.map(\.assistantAnswer) == [prefix])
            try Data().write(to: h.fixture.root.appendingPathComponent(gate))
        }
        await sending.value
        #expect(chat.transcript.map(\.assistantAnswer) == ["Answer!"])
    }

    @Test func refreshListsActiveAssistantsWithoutOpeningAProjectOrChat() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.app.refresh().value
        #expect(h.app.assistants.assistants.value?.map(\.id) == ["assistant-ada", "assistant-bob"])
        #expect(h.app.selectedProject == nil)
        #expect(h.app.selectedCheckout == nil)
    }

    @Test func sendsByStableIDAndReadsSavedChatFromAFreshApp() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.app.refresh().value
        await h.app.openStandaloneChat("assistant-ada").value
        let chat = try #require(h.app.standaloneChat)
        #expect(chat.turns.value == [])
        #expect(try h.fixture.arguments(of: "callosum") == ["assistant", "chat-show", "assistant-ada"])
        #expect(h.app.selectedCheckout == nil)

        chat.draft = "-Ask Ada\nOne more line"
        await chat.send().value
        #expect(chat.reply?.conversationID == "conversation-ada")
        #expect(chat.reply?.answer == "Answer")
        #expect(chat.transcript.count == 1)
        #expect(chat.turns.value?.map(\.runID) == ["run-chat"])
        #expect(try h.recordedChatArguments() == ["assistant-ada", "-Ask Ada\nOne more line"])

        chat.draft = "Unsent draft"
        await h.app.openStandaloneChat("assistant-bob").value
        #expect(h.app.standaloneChat?.turns.value == [])
        await h.app.openStandaloneChat("assistant-ada").value
        #expect(h.app.standaloneChat?.draft == "Unsent draft")

        let reopened = AppModel(defaults: h.defaults, environment: h.environment)
        await reopened.refresh().value
        await reopened.openStandaloneChat("assistant-ada").value
        let resumed = try #require(reopened.standaloneChat)
        #expect(resumed.turns.value?.map(\.answer) == ["Answer"])
        resumed.draft = "Continue"
        await resumed.send().value
        #expect(try h.recordedChatArguments() == ["assistant-ada", "Continue"])
        #expect(resumed.transcript.count == 2)
        #expect(reopened.selectedProject == nil)
        #expect(reopened.selectedCheckout == nil)
    }

    @Test func attachmentsAreSentOnceAndReturnWithARefusedMessage() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.app.refresh().value
        await h.app.openStandaloneChat("assistant-ada").value
        let chat = try #require(h.app.standaloneChat)
        let file = h.fixture.root.appendingPathComponent("shot one.png")
        chat.attachments = [file]
        #expect(!chat.canSend, "a file still needs a message")
        chat.draft = "What is this?"
        await chat.send().value
        #expect(try h.recordedChatArguments() == ["--attach", file.path, "assistant-ada", "What is this?"])
        #expect(chat.reply?.attachments == [file])
        #expect(chat.attachments.isEmpty)

        chat.attachments = [file]
        chat.draft = "Again"
        try Data().write(to: h.fixture.root.appendingPathComponent("archived"))
        await chat.send().value
        #expect(chat.draft == "Again")
        #expect(chat.attachments == [file], "nothing was accepted, so nothing may be lost")
    }

    @Test func menuBarSendsInTheSharedChatWithoutChangingTheWindow() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.app.refresh().value
        let chat = try #require(h.app.standaloneChat(for: "assistant-ada"))
        await chat.reload().value
        chat.draft = "From the menu bar"
        await chat.send().value

        #expect(try h.recordedChatArguments() == ["assistant-ada", "From the menu bar"])
        #expect(chat.reply?.answer == "Answer")
        #expect(h.app.standaloneChat == nil)
        #expect(!h.app.showingAssistantChat)

        await h.app.openStandaloneChat("assistant-ada").value
        #expect(h.app.standaloneChat === chat)
        #expect(chat.turns.value?.map(\.runID) == ["run-chat"])
    }

    @Test func menuBarFallsBackWhenTheChosenAssistantIsGone() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        #expect(h.app.menuBarAssistant("assistant-ada") == nil)
        await h.app.refresh().value
        #expect(h.app.menuBarAssistant("")?.id == "assistant-ada")
        #expect(h.app.menuBarAssistant("assistant-bob")?.id == "assistant-bob")
        try Data().write(to: h.fixture.root.appendingPathComponent("archived"))
        await h.app.reloadAssistantChats().value
        #expect(h.app.menuBarAssistant("assistant-ada")?.id == "assistant-bob")
        #expect(h.app.standaloneChat(for: "assistant-ada") == nil)
    }

    @Test func menuBarBadgeCountsRepliesAndWorkReportsUntilTheChatIsViewed() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.app.refresh().value
        let chat = try #require(h.app.standaloneChat(for: "assistant-ada"))
        await chat.reload().value
        chat.setViewed(true, by: .menuBar)
        chat.draft = "Delegate"
        let sending = chat.send()
        while chat.turns.value?.isEmpty != false, !Task.isCancelled { try await Task.sleep(for: .milliseconds(10)) }
        #expect(h.app.unreadReplies(for: "assistant-ada") == 0, "a reply on screen is read")

        // The panel closes, then the assistant reports back on its own.
        chat.setViewed(false, by: .menuBar)
        try Data().write(to: h.fixture.root.appendingPathComponent("release"))
        await sending.value
        while chat.unread == 0, !Task.isCancelled { try await Task.sleep(for: .milliseconds(10)) }
        #expect(h.app.unreadReplies(for: "assistant-ada") == 1)
        #expect(h.app.unreadReplies(for: "assistant-bob") == 0)
        #expect(chat.transcript.last?.saved?.answer == "Crumble is fine.")
        await chat.reload().value
        #expect(chat.unread == 1, "reading the same history again adds nothing")

        chat.setViewed(true, by: .window)
        #expect(h.app.unreadReplies(for: "assistant-ada") == 0)
    }

    @Test func anAssistantIsMarkedWhileItsProjectWorkRunsAndNotifiesOnceItReports() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        var notices: [WorkNotice] = []
        h.app.onWorkFinished = { notices.append($0) }
        await h.app.refresh().value
        let chat = try #require(h.app.standaloneChat(for: "assistant-ada"))
        await chat.reload().value
        chat.setViewed(true, by: .window)
        chat.draft = "Delegate"
        let sending = chat.send()
        while !chat.hasRunningWork || chat.turns.value?.isEmpty != false, !Task.isCancelled { try await Task.sleep(for: .milliseconds(10)) }
        #expect(h.app.isAssistantWorking("assistant-ada", host: nil))
        #expect(!h.app.isAssistantWorking("assistant-bob", host: nil))
        #expect(h.app.isWorking(conversation: "conv-work"))
        #expect(notices.isEmpty)

        chat.setViewed(false, by: .window)
        try Data().write(to: h.fixture.root.appendingPathComponent("release"))
        await sending.value
        while chat.unread == 0, !Task.isCancelled { try await Task.sleep(for: .milliseconds(10)) }
        #expect(!h.app.isAssistantWorking("assistant-ada", host: nil))
        #expect(!h.app.isWorking(conversation: "conv-work"))
        #expect(notices == [WorkNotice(title: "Ada", body: "Sent you a reply.", destination: .assistant(id: "assistant-ada", host: nil))])
    }

    @Test func menuBarBadgeIgnoresHistoryFromBeforeLaunch() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.app.refresh().value
        let chat = try #require(h.app.standaloneChat(for: "assistant-ada"))
        await chat.reload().value
        chat.draft = "Hello"
        await chat.send().value
        #expect(chat.unread == 1)

        let reopened = AppModel(defaults: h.defaults, environment: h.environment)
        await reopened.refresh().value
        let later = try #require(reopened.standaloneChat(for: "assistant-ada"))
        await later.reload().value
        #expect(later.turns.value?.count == 1)
        #expect(later.unread == 0)
    }

    @Test func menuBarQuitDetachesAReplyWithoutAWindow() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.app.refresh().value
        let chat = try #require(h.app.standaloneChat(for: "assistant-ada"))
        await chat.reload().value
        chat.draft = "Wait"
        let sending = chat.send()
        while chat.reply?.runID == nil, chat.reply?.isRunning == true { try await Task.sleep(for: .milliseconds(10)) }
        #expect(chat.reply?.isRunning == true)
        h.app.prepareToQuit()
        await sending.value
        #expect(chat.reply?.stopRequested == false)
        #expect(FileManager.default.fileExists(atPath: h.fixture.root.appendingPathComponent("detached").path))
        #expect(!FileManager.default.fileExists(atPath: h.fixture.root.appendingPathComponent("turn.json").path),
                "detaching did not publish the saved cancellation produced by Stop")
        #expect(chat.unread == 0)
        try h.fixture.write(#"{"run_id":"run-chat","prompt":"Wait","steering":[],"outcome":"completed","answer":"Finished"}"#, to: "turn.json")
        let reopened = AppModel(defaults: h.defaults, environment: h.environment)
        await reopened.refresh().value
        await reopened.openStandaloneChat("assistant-ada").value
        #expect(reopened.standaloneChat?.turns.value?.last?.answer == "Finished")
    }

    @Test(arguments: [true, false])
    func newProjectWorkAppearsInTheSidebarWithoutChangingSelection(targetSelected: Bool) async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        let target = h.fixture.checkout
        let other = h.fixture.root.appendingPathComponent("other", isDirectory: true)
        try FileManager.default.createDirectory(at: other, withIntermediateDirectories: true)
        await h.app.addProject(targetSelected ? other : target).value
        await h.app.addProject(targetSelected ? target : other).value
        await h.app.refresh().value
        await h.app.openStandaloneChat("assistant-ada").value
        let chat = try #require(h.app.standaloneChat)
        let checkout = h.app.selectedCheckout
        let project = h.app.selectedProject
        let detail = h.app.detail
        #expect(h.app.projectThreads.value == [])
        #expect(h.app.threads(of: target.path).isEmpty)

        chat.draft = "Delegate"
        let sending = chat.send()
        let deadline = ContinuousClock.now + .seconds(2)
        while h.app.threads(of: target.path).isEmpty, ContinuousClock.now < deadline {
            try await Task.sleep(for: .milliseconds(10))
        }
        #expect(chat.work(for: "run-chat").first?.isRunning == true)
        #expect(h.app.threads(of: target.path).map(\.id) == ["conv-work"])
        #expect(h.app.threads(of: other.path).isEmpty)
        #expect(h.app.isWorking(project: target.path))
        #expect(h.app.projectThreads.value?.map(\.id) == (targetSelected ? ["conv-work"] : []))
        #expect(h.app.standaloneChat === chat)
        #expect(h.app.selectedProject == project && h.app.selectedCheckout == checkout && h.app.detail == detail)

        try h.fixture.write("", to: "release")
        await sending.value
        #expect(h.app.threads(of: target.path).map(\.id) == ["conv-work"])
        #expect(h.app.standaloneChat === chat)
    }

    @Test func delegatedWorkFreesTheComposerAndShowsTheSavedReport() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.app.refresh().value
        await h.app.openStandaloneChat("assistant-ada").value
        let chat = try #require(h.app.standaloneChat)
        chat.draft = "Delegate"
        let sending = chat.send()
        let deadline = ContinuousClock.now + .seconds(3)
        while chat.work(for: "run-chat").first?.isRunning != true || chat.turns.value?.isEmpty != false {
            if ContinuousClock.now >= deadline { break }
            try await Task.sleep(for: .milliseconds(10))
        }
        let running = try #require(chat.work(for: "run-chat").first)
        #expect(running.project == "crumble")
        #expect(running.isRunning)
        #expect(running.workspace == "/checkouts/crumble")
        #expect(chat.reply?.isRunning == false)
        #expect(chat.replyActivity == nil)
        #expect(chat.toolbarMascotState == .working)
        chat.draft = "While it runs"
        #expect(chat.canSend)

        try Data().write(to: h.fixture.root.appendingPathComponent("release"))
        await sending.value
        while chat.turns.value?.count != 2 {
            if ContinuousClock.now >= deadline + .seconds(3) { break }
            try await Task.sleep(for: .milliseconds(10))
        }
        let done = try #require(chat.work(for: "run-chat").first)
        #expect(done.outcome == .completed)
        #expect(!done.isRunning)
        #expect(chat.turns.value?.last?.userMessage == nil)
        #expect(chat.turns.value?.last?.answer == "Crumble is fine.")
        #expect(chat.workFailures.isEmpty)
        #expect(chat.replyActivity == nil)
        #expect(chat.toolbarMascotState == .idle)

        await h.app.selectCheckout(Checkout(path: done.workspace ?? ""), detail: .conversation(done.conversationID)).value
        #expect(h.app.standaloneChat == nil)
        #expect(h.app.selectedCheckout?.path == "/checkouts/crumble")
    }

    @Test func failedReportShowsTheCLIErrorWithoutChangingTheCompletedWork() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.app.refresh().value
        await h.app.openStandaloneChat("assistant-ada").value
        let chat = try #require(h.app.standaloneChat)
        chat.draft = "Delegate"
        try Data().write(to: h.fixture.root.appendingPathComponent("fail-report"))
        try Data().write(to: h.fixture.root.appendingPathComponent("release"))
        await chat.send().value

        #expect(chat.work(for: "run-chat").first?.outcome == .completed)
        #expect(chat.turns.value?.count == 1)
        #expect(chat.workFailures["run-chat"] == #"callosum: work in "crumble": could not report it in the assistant chat: fixture failed"#)
    }

    @Test func savedModelOverrideComesBeforeTheAssistantID() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.app.refresh().value
        await h.app.openStandaloneChat("assistant-bob").value
        let chat = try #require(h.app.standaloneChat)
        chat.draft = "Ask Bob"
        await chat.send().value
        #expect(try h.recordedChatArguments() == ["--upstream", "fixture-provider", "--model", "fixture model", "--effort", "high", "assistant-bob", "Ask Bob"])
    }

    @Test func staleArchiveRefusalRestoresDraftAndRefreshDisablesSending() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.app.refresh().value
        await h.app.openStandaloneChat("assistant-ada").value
        let chat = try #require(h.app.standaloneChat)
        try Data().write(to: h.fixture.root.appendingPathComponent("archived"))
        chat.draft = "Hello?"
        await chat.send().value
        #expect(chat.reply?.messages == ["callosum: assistant is archived"])
        #expect(chat.reply?.runID == nil)
        #expect(chat.reply?.exitStatus == 1)
        #expect(chat.draft == "Hello?")

        await h.app.reloadAssistantChats().value
        #expect(h.app.assistants.assistants.value?.map(\.id) == ["assistant-bob"])
        #expect(chat.isActive == false)
        #expect(!chat.canSend)
        await chat.send().value
        #expect(try h.fixture.arguments(of: "callosum") == ["read", "assistants"])
        h.app.closeStandaloneChat()
        await h.app.openStandaloneChat("assistant-ada").value
        #expect(h.app.standaloneChat == nil)
    }

    @Test func stopInterruptsTheAcceptedTurnAndReadsItsSavedCancellation() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.app.refresh().value
        await h.app.openStandaloneChat("assistant-ada").value
        let chat = try #require(h.app.standaloneChat)
        chat.draft = "Wait"
        let sending = chat.send()
        #expect(chat.replyActivity?.rawValue == "Thinking…")
        #expect(chat.replyActivity?.mascotState == .thinking)
        #expect(chat.toolbarMascotState == .thinking)
        let deadline = ContinuousClock.now + .seconds(3)
        while chat.reply?.answer != "Partial" || chat.reply?.state != "streaming" {
            if ContinuousClock.now >= deadline { break }
            try await Task.sleep(for: .milliseconds(10))
        }
        #expect(chat.reply?.isRunning == true)
        #expect(chat.reply?.runID == "run-chat")
        #expect(chat.reply?.answer == "Partial")
        #expect(chat.replyActivity?.rawValue == "Typing…")
        #expect(chat.replyActivity?.mascotState == .working)
        #expect(chat.toolbarMascotState == .working)
        chat.draft = "Next message"
        #expect(!chat.canSend)
        chat.stop()
        #expect(chat.reply?.stopRequested == true)
        #expect(chat.replyActivity?.rawValue == "Stopping…")
        #expect(chat.replyActivity?.mascotState == .waiting)
        #expect(chat.toolbarMascotState == .waiting)
        await sending.value
        #expect(chat.reply?.exitStatus == 130)
        #expect(chat.replyActivity == nil)
        #expect(chat.toolbarMascotState == .idle)
        #expect(chat.failureDetail == nil)
        #expect(chat.turns.value?.map(\.outcome) == ["cancelled"])
        #expect(chat.transcript.count == 1)
        #expect(chat.draft == "Next message")
        #expect(chat.canSend)
    }

    @Test func acceptedFailureKeepsTheSavedTurnAndAllowsAFollowUp() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.app.refresh().value
        await h.app.openStandaloneChat("assistant-ada").value
        let chat = try #require(h.app.standaloneChat)
        chat.draft = "Fail"
        await chat.send().value
        #expect(chat.reply?.runID == "run-chat")
        #expect(chat.reply?.exitStatus == 1)
        #expect(chat.failureDetail == "callosum: fixture failed")
        #expect(chat.replyActivity == nil)
        #expect(chat.toolbarMascotState == .idle)
        #expect(chat.transcript.count == 1)
        #expect(chat.turns.value?.map(\.outcome) == ["failed"])
        #expect(chat.draft.isEmpty)

        chat.draft = "Continue"
        await chat.send().value
        #expect(chat.turns.value?.map(\.outcome) == ["failed", "completed"])
    }

    @Test func failedTranscriptLoadIsNotTreatedAsANewChat() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.app.refresh().value
        try Data().write(to: h.fixture.root.appendingPathComponent("unreadable"))
        await h.app.openStandaloneChat("assistant-ada").value
        let chat = try #require(h.app.standaloneChat)
        guard case .failed(let reason) = chat.turns else {
            Issue.record("Expected the chat read to fail")
            return
        }
        #expect(reason.contains("unavailable"))
        chat.draft = "Unsent message"
        #expect(!chat.canSend)
        try FileManager.default.removeItem(at: h.fixture.root.appendingPathComponent("unreadable"))
        await chat.reload().value
        #expect(chat.turns.value == [])
        #expect(chat.canSend)
    }

    private struct Harness {
        let fixture: Fixture
        let app: AppModel
        let defaults: UserDefaults
        let environment: [String: String]

        @MainActor init() throws {
            let f = try Fixture()
            fixture = f
            let bin = try f.script("callosum", #"""
                case "$1 $2" in
                'read assistants')
                    ada='{"id":"assistant-ada","name":"Ada","created":"2026-07-12T10:00:00Z"},'
                    [ ! -f '\#(f.root.path)/archived' ] || ada=''
                    printf '%s\n' '{"version":1,"assistants":['"$ada"'{"id":"assistant-bob","name":"Bob","created":"2026-07-12T10:00:00Z"}]}'
                    ;;
                'read conversations') printf '%s\n' '{"version":1,"conversations":[]}' ;;
                'read threads')
                    if [ "$(pwd -P)" = '\#(f.checkout.path)' ] && [ -f '\#(f.root.path)/project-work' ]; then
                        printf '%s\n' '{"version":1,"threads":[{"id":"conv-work","workspace":"\#(f.checkout.path)","title":"Project work","state":"running","updated":"2026-07-12T10:00:00Z"}]}'
                    else
                        printf '%s\n' '{"version":1,"threads":[]}'
                    fi ;;
                'read project-agent-chats') printf '%s\n' '{"version":1,"agents":[]}' ;;
                'assistant chat-show')
                    [ $# -eq 3 ] || exit 8
                    case "$3" in assistant-ada|assistant-bob) ;; *) exit 8;; esac
                    root='\#(f.root.path)'
                    if [ "$3" = assistant-ada ] && [ -f "$root/archived" ]; then
                        echo 'callosum: assistant is archived' >&2
                        exit 1
                    fi
                    if [ -f "$root/unreadable" ]; then
                        echo 'callosum: transcript unavailable' >&2
                        exit 1
                    fi
                    if [ "$3" = assistant-ada ] && [ -f "$root/turn.json" ]; then
                        printf '%s' '{"version":1,"id":"conversation-ada","turns":['
                        /bin/cat "$root/turn.json"
                        printf ']}'
                    else
                        printf '%s\n' '{"version":1,"id":"","turns":[]}'
                    fi
                    ;;
                'assistant chat')
                    root='\#(f.root.path)'
                    shift 2
                    : > "$root/chat.argv"
                    for arg in "$@"; do printf '%s\000' "$arg" >> "$root/chat.argv"; done
                    if [ "$1" = --upstream ]; then
                        [ "$2" = fixture-provider ] && [ "$3" = --model ] && [ "$4" = 'fixture model' ] || exit 8
                        [ "$5" = --effort ] && [ "$6" = high ] && [ "$7" = assistant-bob ] || exit 8
                        shift 6
                    fi
                    while [ "$1" = --attach ]; do shift 2; done
                    [ $# -eq 2 ] || exit 8
                    if [ "$1" = assistant-bob ]; then
                        printf 'conversation=conversation-bob run=run-bob\n' >&2
                        printf 'Answer'
                        exit 0
                    fi
                    [ "$1" = assistant-ada ] || exit 8
                    if [ -f "$root/archived" ]; then
                        echo 'callosum: assistant is archived' >&2
                        exit 1
                    fi
                    if [ "$2" = Stream ]; then
                        printf 'conversation=conversation-ada run=run-chat\nstate=streaming\n' >&2
                        printf 'An'
                        for gate in next release; do
                            for i in $(/usr/bin/seq 1 500); do [ -f "$root/$gate" ] && break; /bin/sleep 0.01; done
                            if [ "$gate" = next ]; then printf 'swer'; fi
                        done
                        printf '%s' '{"run_id":"run-chat","prompt":"Stream","steering":[],"outcome":"completed","answer":"Answer!"}' > "$root/turn.json"
                        exit 0
                    elif [ "$2" = Wait ]; then
                        trap 'printf "%s" '\''{"run_id":"run-chat","prompt":"Wait","steering":[],"outcome":"cancelled","answer":"Partial"}'\'' > "$root/turn.json"; exit 130' INT
                        trap 'touch "$root/detached"; exit 143' TERM
                        printf 'conversation=conversation-ada run=run-chat\nstate=streaming\n' >&2
                        printf 'Partial'
                        for i in 1 2 3 4 5; do /bin/sleep 1; done
                        exit 9
                    elif [ "$2" = Delegate ]; then
                        work='"project_work":[{"project_id":"p1","project_name":"crumble","workspace":"/checkouts/crumble","conversation_id":"conv-work","run_id":"run-work","outcome":"'
                        printf '%s' '{"run_id":"run-chat","prompt":"Delegate","steering":[],"outcome":"completed","answer":"Starting.",'"$work"'running"}]}' > "$root/turn.json"
                        printf 'conversation=conversation-ada run=run-chat\n' >&2
                        printf 'Starting.'
                        : > "$root/project-work"
                        printf 'project_session=conv-work run=run-work source_run=run-chat project="crumble"\n' >&2
                        for i in $(/usr/bin/seq 1 500); do [ -f "$root/release" ] && break; /bin/sleep 0.01; done
                        if [ -f "$root/fail-report" ]; then
                            printf '%s' '{"run_id":"run-chat","prompt":"Delegate","steering":[],"outcome":"completed","answer":"Starting.",'"$work"'completed"}]}' > "$root/turn.json"
                            printf 'project_session_end=completed run=run-work source_run=run-chat project="crumble"\n' >&2
                            printf 'callosum: work in "crumble": could not report it in the assistant chat: fixture failed\n' >&2
                            exit 1
                        fi
                        printf '%s' '{"run_id":"run-chat","prompt":"Delegate","steering":[],"outcome":"completed","answer":"Starting.",'"$work"'completed"}]},{"run_id":"run-report","prompt":"","steering":[],"outcome":"completed","answer":"Crumble is fine.","project_session_reply":true}' > "$root/turn.json"
                        printf 'project_session_end=completed run=run-work source_run=run-chat project="crumble"\n' >&2
                        exit 0
                    elif [ "$2" = Fail ]; then
                        printf '%s' '{"run_id":"run-chat","prompt":"Fail","steering":[],"outcome":"failed","answer":""}' > "$root/turn.json"
                        printf 'conversation=conversation-ada run=run-chat\nrun=run-chat outcome=failed partial=false upstream_outcome=failed elapsed=1ms ttft=unknown tokens=unknown\ncallosum: fixture failed\n' >&2
                        exit 1
                    elif [ "$2" = Continue ]; then
                        [ -f "$root/turn.json" ] || exit 8
                        printf '%s' ',{"run_id":"run-next","prompt":"Continue","steering":[],"outcome":"completed","answer":"Answer"}' >> "$root/turn.json"
                        printf 'conversation=conversation-ada run=run-next\n' >&2
                    else
                        printf '%s' '{"run_id":"run-chat","prompt":"-Ask Ada\nOne more line","steering":[],"outcome":"completed","answer":"Answer"}' > "$root/turn.json"
                        printf 'conversation=conversation-ada run=run-chat\n' >&2
                    fi
                    printf 'Answer'
                    ;;
                *) exit 2 ;;
                esac
                """#)
            environment = ["PATH": "", "CALLOSUM_BIN": bin.path]
            defaults = UserDefaults(suiteName: "standalone-chat-\(UUID())")!
            let models = ["assistant-bob": TurnModelChoice(upstream: "fixture-provider", model: "fixture model", effort: .high)]
            defaults.register(defaults: ["assistantModelChoices": try JSONEncoder().encode(models)])
            app = AppModel(defaults: defaults, environment: environment)
        }

        func recordedChatArguments() throws -> [String] {
            let data = try Data(contentsOf: fixture.root.appendingPathComponent("chat.argv"))
            return data.split(separator: 0).map { String(decoding: $0, as: UTF8.self) }
        }
    }
}
