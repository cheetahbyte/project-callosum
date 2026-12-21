import CallosumKit
@testable import CallosumDesktopUI
import Foundation
import Testing

@Suite @MainActor struct ProjectAgentChatModelTests {
    @Test func opensAndContinuesDedicatedChatWithoutSelectingAProject() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.model.refresh().value
        let entry = try #require(h.model.agentChats.entries.value?.first)
        #expect(h.model.selectedProject == nil)
        #expect(h.model.selectedCheckout == nil)
        await h.model.agentChats.open(entry).value
        let chat = try #require(h.model.agentChats.selected)
        #expect(chat.turns.value == [])
        chat.draft = "Ask Ada"
        await chat.send().value
        #expect(chat.conversationID == "dedicated")
        #expect(chat.reply?.answer == "Answer")
        #expect(chat.turns.value?.map(\.prompt) == ["Ask Ada"])
        #expect(try h.fixture.directory(of: "callosum") == h.fixture.checkout.path)
        chat.draft = "Unsent draft"
        h.model.agentChats.close()
        await h.model.agentChats.open(entry).value
        #expect(h.model.agentChats.selected?.draft == "Unsent draft")
        #expect(h.model.agentChats.selected?.turns.value?.map(\.runID) == ["run-chat"])
    }

    @Test func providerSettingsCheckTheOpenAgentChatWithoutSelectingAProject() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.model.refresh().value
        let entry = try #require(h.model.agentChats.entries.value?.first)
        let provider = ProviderSetupModel()
        #expect(provider.status(for: ProviderSetupModel.settingsRequest(for: h.model)) == .noCheckout)

        await h.model.agentChats.open(entry).value
        let request = ProviderSetupModel.settingsRequest(for: h.model)
        await provider.load(request)
        guard case .loaded(let setup) = provider.status(for: request) else {
            Issue.record("Provider Setup did not load for the open agent chat")
            return
        }
        #expect(setup.missing == [.upstream])
        #expect(try h.fixture.directory(of: "callosum") == h.fixture.checkout.path)
        #expect(h.model.selectedCheckout == nil)
        #expect(h.model.agentChats.selected?.entry.id == entry.id)
    }

    @Test func assignmentAndTakeoverDoNotReplaceTheDedicatedChat() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.model.refresh().value
        let entry = try #require(h.model.agentChats.entries.value?.first)
        await h.model.agentChats.open(entry).value
        let chat = try #require(h.model.agentChats.selected)
        await chat.assign("Independent work").value
        #expect(chat.assignment?.conversationID == "assigned")
        #expect(chat.assignment?.answer == "Work output")
        #expect(chat.conversationID == nil)
        #expect(chat.turns.value == [])
        let args = try h.fixture.arguments(of: "callosum")
        #expect(args.prefix(3) == ["project", "assign", "--id"])
        #expect(UUID(uuidString: args[3]) != nil)
        #expect(args.suffix(2) == ["Ada", "Independent work"])
        await chat.takeOver("ass").value
        #expect(chat.takeover.value == nil)
        #expect(try h.fixture.arguments(of: "callosum") == ["read", "conversation", "ass"])
        await chat.takeOver("assigned").value
        #expect(chat.takeover.value == "assigned")
        #expect(try h.fixture.arguments(of: "callosum") == ["project", "takeover", "Ada", "assigned"])
        #expect(chat.conversationID == nil)
    }

    @Test func chatSessionAcceptanceDoesNotReplaceTheChatConversation() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.model.refresh().value
        let entry = try #require(h.model.agentChats.entries.value?.first)
        await h.model.agentChats.open(entry).value
        let chat = try #require(h.model.agentChats.selected)
        chat.draft = "Start a session"
        await chat.send().value
        #expect(chat.workSession(for: "run-chat")?.conversationID == "assigned")
        #expect(chat.workSession(for: "run-chat")?.outcome == nil)
        #expect(chat.workSession(for: "run-chat")?.isMonitoring == false)
        #expect(chat.conversationID == "dedicated")
        chat.draft = "Start another"
        await chat.send().value
        #expect(chat.workSession(for: "run-chat")?.conversationID == "assigned")
        #expect(chat.workSession(for: "run-second")?.conversationID == "second")
        #expect(chat.workSession(for: "run-second")?.outcome == .completed)
    }

    @Test func refusedWorkLaunchKeepsTheChatAnswerWithoutALink() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.model.refresh().value
        let entry = try #require(h.model.agentChats.entries.value?.first)
        await h.model.agentChats.open(entry).value
        let chat = try #require(h.model.agentChats.selected)
        chat.draft = "Refuse launch"
        await chat.send().value
        #expect(chat.reply?.exitStatus == 1)
        #expect(chat.turns.value?.first?.outcome == "completed")
        #expect(chat.reply?.answer == "Answer")
        #expect(chat.workSession(for: "run-chat") == nil)
        #expect(chat.draft.isEmpty)
        #expect(!chat.isBusy)
    }

    @Test(arguments: ["completed", "failed", "cancelled"])
    func canSendWhileAcceptedWorkIsBlocked(outcome: String) async throws {
        let h = try Harness()
        let release = h.fixture.checkout.appendingPathComponent("release-work")
        defer { h.fixture.remove() }
        await h.model.refresh().value
        let entry = try #require(h.model.agentChats.entries.value?.first)
        await h.model.agentChats.open(entry).value
        let chat = try #require(h.model.agentChats.selected)
        chat.draft = "Hold work"
        let work = chat.send()
        defer { try? Data("completed".utf8).write(to: release) }
        try await waitUntil {
            chat.workSession(for: "run-chat")?.isMonitoring == true &&
                chat.transcript.first?.saved?.answer == "Saved before exit"
        }
        chat.draft = "Keep talking"
        #expect(chat.canSend)
        await chat.send().value
        #expect(chat.reply?.text == "Keep talking")
        #expect(chat.workSession(for: "run-chat")?.isMonitoring == true)
        chat.draft = "Unsent draft"
        let otherEntry = try #require(h.model.agentChats.entries.value?.last)
        await h.model.agentChats.open(otherEntry).value
        let other = try #require(h.model.agentChats.selected)
        if outcome == "cancelled" {
            chat.stopWork(from: "run-chat")
        } else {
            try Data(outcome.utf8).write(to: release, options: .atomic)
        }
        await work.value
        #expect(chat.workSession(for: "run-chat")?.outcome?.rawValue == outcome)
        #expect(other.workSession(for: "run-chat") == nil)
        #expect(chat.reply?.text == "Keep talking")
        #expect(chat.draft == "Unsent draft")
        #expect(try String(contentsOf: h.fixture.checkout.appendingPathComponent("work-starts"), encoding: .utf8) == "start\n")
        await h.model.agentChats.open(entry).value
        #expect(h.model.agentChats.selected === chat)
        #expect(chat.workSession(for: "run-chat")?.outcome?.rawValue == outcome)
        #expect(chat.transcript.filter { ($0.saved?.runID ?? $0.local?.runID) == "run-chat" }.count == 1)

        let reopened = AppModel(defaults: h.defaults, environment: h.environment)
        await reopened.refresh().value
        await reopened.agentChats.open(entry).value
        let reloaded = try #require(reopened.agentChats.selected)
        #expect(reloaded.workSession(for: "run-chat")?.outcome?.rawValue == outcome)
        #expect(reloaded.workSession(for: "run-chat")?.conversationID == "assigned")
        #expect(reloaded.workSession(for: "run-chat")?.isMonitoring == false)
    }

    @Test func assistantReportsFinishedWorkWithoutAnotherSend() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.model.refresh().value
        let entry = try #require(h.model.agentChats.entries.value?.first)
        await h.model.agentChats.open(entry).value
        let chat = try #require(h.model.agentChats.selected)
        chat.draft = "Hold work"
        let work = chat.send()
        let release = h.fixture.checkout.appendingPathComponent("release-work")
        defer { try? Data("completed".utf8).write(to: release) }
        try await waitUntil { chat.transcript.first?.saved?.answer == "Saved before exit" }
        chat.draft = "Still drafting"
        try Data("completed".utf8).write(to: release, options: .atomic)
        await work.value
        #expect(chat.transcript.map { $0.saved?.answer } == ["Saved before exit", "Committed abc123."])
        #expect(chat.transcript.first?.saved?.userMessage == "Hold work")
        #expect(chat.transcript.last?.saved?.userMessage == nil)
        #expect(chat.draft == "Still drafting")
        await chat.reloadTurns().value
        #expect(chat.transcript.count == 2)
    }

    @Test func openWorkSessionRefreshesWhenTheAssignmentFinishes() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.model.refresh().value
        let entry = try #require(h.model.agentChats.entries.value?.first)
        await h.model.agentChats.open(entry).value
        let chat = try #require(h.model.agentChats.selected)
        chat.draft = "Hold work"
        let work = chat.send()
        let release = h.fixture.checkout.appendingPathComponent("release-work")
        defer { try? Data("completed".utf8).write(to: release) }
        try await waitUntil { chat.workSession(for: "run-chat")?.isMonitoring == true }
        h.model.openProjectAgentSession("assigned", from: chat)
        try await waitUntil { h.model.turns.value?.first?.outcome == "unfinished" }
        try Data("completed".utf8).write(to: release, options: .atomic)
        await work.value
        try await waitUntil { h.model.turns.value?.first?.answer == "Finished review" }
        #expect(h.model.detail == .conversation("assigned"))
    }

    @Test func canSendWhileExplicitAssignmentIsBlocked() async throws {
        let h = try Harness()
        let release = h.fixture.checkout.appendingPathComponent("release-work")
        defer { h.fixture.remove() }
        await h.model.refresh().value
        let entry = try #require(h.model.agentChats.entries.value?.first)
        await h.model.agentChats.open(entry).value
        let chat = try #require(h.model.agentChats.selected)
        let work = chat.assign("Hold assignment")
        defer { try? Data().write(to: release) }
        try await waitUntil { chat.assignment?.conversationID == "assigned" }
        chat.draft = "Keep talking"
        #expect(chat.canSend)
        await chat.send().value
        #expect(chat.reply?.runID == "run-followup")
        #expect(chat.assignment?.isRunning == true)
        try Data().write(to: release)
        await work.value
        #expect(chat.assignment?.answer == "Work output")
        #expect(chat.reply?.text == "Keep talking")
    }

    private func waitUntil(_ ready: () -> Bool) async throws {
        let clock = ContinuousClock()
        let deadline = clock.now + .seconds(3)
        while !ready(), clock.now < deadline { try await Task.sleep(for: .milliseconds(10)) }
        try #require(ready())
    }

    @Test func offersNamedTakeoverTargetsOnlyInTheAgentCheckout() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.model.refresh().value
        let entry = try #require(h.model.agentChats.entries.value?.first)
        await h.model.agentChats.open(entry).value
        let chat = try #require(h.model.agentChats.selected)
        let targets = try await chat.takeoverTargets(excluding: ["dedicated"])
        #expect(targets.map(\.title) == ["Release notes"])
        let target = try #require(targets.first)
        await chat.takeOver(target.id).value
        #expect(chat.takeover.value == "assigned")
        #expect(try h.fixture.arguments(of: "callosum") == ["project", "takeover", "Ada", "assigned"])
    }

    @Test func assistantDefaultPersistsAndOpenChatsFollowChanges() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.model.refresh().value
        let entry = try #require(h.model.agentChats.entries.value?.first)
        h.model.setAssistantModelChoice(.init(upstream: "fixture", model: "fixture-model"), for: entry.agentID)
        let reopened = AppModel(defaults: h.defaults, environment: h.environment)
        await reopened.refresh().value
        await reopened.agentChats.open(entry).value
        let chat = try #require(reopened.agentChats.selected)
        #expect(chat.modelChoice == .init(upstream: "fixture", model: "fixture-model"))
        #expect(reopened.assistantModelChoice("another-assistant") == .init())
        #expect(chat.reply == nil)
        reopened.setAssistantModelChoice(.init(upstream: "other", model: "updated"), for: entry.agentID)
        #expect(chat.modelChoice == .init(upstream: "other", model: "updated"))
        reopened.setAssistantModelChoice(.init(), for: entry.agentID)
        #expect(chat.modelChoice == .init())
        #expect(reopened.assistantModelChoice(entry.agentID) == .init())
    }

    @Test func selectingAModelLetsTheUnsentDraftReachTheAgent() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.model.refresh().value
        let entry = try #require(h.model.agentChats.entries.value?.first)
        await h.model.agentChats.open(entry).value
        let chat = try #require(h.model.agentChats.selected)
        chat.draft = "Choose target"
        await chat.send().value
        #expect(chat.needsModelSelection)
        #expect(chat.draft == "Choose target")
        let catalog = try await h.model.assistants.discoverModels()
        let model = try #require(catalog.models.first)
        h.model.setAssistantModelChoice(.init(upstream: model.upstream, model: model.id), for: entry.agentID)
        #expect(!chat.needsModelSelection)
        #expect(chat.draft == "Choose target")
        await chat.send().value
        #expect(chat.reply?.answer == "Answer")
        #expect(chat.conversationID == "dedicated")
        #expect(!chat.needsModelSelection)
        #expect(h.model.selectedCheckout == nil)
    }

    @Test func refusalShowsTheErrorAndReturnsTheUnsentMessage() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.model.refresh().value
        let entry = try #require(h.model.agentChats.entries.value?.first)
        await h.model.agentChats.open(entry).value
        let chat = try #require(h.model.agentChats.selected)
        chat.draft = "busy"
        await chat.send().value
        #expect(chat.reply?.exitStatus == 1)
        #expect(chat.reply?.messages == ["callosum: workspace is busy"])
        #expect(chat.draft == "busy")
        #expect(chat.conversationID == nil)
    }

    @MainActor private struct Harness {
        let fixture: Fixture
        let model: AppModel
        let defaults: UserDefaults
        let environment: [String: String]

        init() throws {
            let f = try Fixture()
            fixture = f
            let bin = try f.script("callosum", #"""
                if [ "$1 $2" = 'read project-agent-chats' ]; then
                    conversation=null
                    [ -f '\#(f.checkout.path)/work-starts' ] && conversation='"dedicated"'
                    printf '%s%s%s\n' '{"version":1,"agents":[{"project_id":"one","project_name":"First","id":"ada","name":"Ada","workspace":"\#(f.checkout.path)","conversation_id":' "$conversation" '},{"project_id":"one","project_name":"First","id":"bob","name":"Bob","workspace":"\#(f.checkout.path)"}]}'
                    exit 0
                fi
                [ "$(pwd -P)" = '\#(f.checkout.path)' ] || exit 9
                case "$1 $2" in
                'models --json')
                    printf '%s\n' '{"version":1,"upstreams":["fixture"],"models":[{"upstream":"fixture","id":"fixture-model","efforts":[]}],"failures":[]}'
                    ;;
                'project chat')
                    if [ "$5 $6 $7 $8" = '--upstream fixture --model fixture-model' ]; then
                        [ "$3" = --id ] && [ -n "$4" ] && [ "$9" = Ada ] && [ "${10}" = 'Choose target' ] && [ $# -eq 10 ] || exit 8
                        printf 'conversation=dedicated run=run-chat\n' >&2
                        printf 'Answer'
                        exit 0
                    elif [ "$6" = 'Choose target' ]; then
                        echo 'callosum: set SOMA_UPSTREAM before running inference, or upstream in the user configuration file' >&2
                        exit 1
                    fi
                    [ "$3" = --id ] && [ -n "$4" ] && [ "$5" = Ada ] && [ $# -eq 6 ] || exit 8
                    if [ "$6" = busy ]; then echo 'callosum: workspace is busy' >&2; exit 1; fi
                    if [ "$6" = 'Keep talking' ]; then
                        printf 'conversation=dedicated run=run-followup\n' >&2
                        printf 'Answer'
                        exit 0
                    fi
                    if [ "$6" = 'Start another' ]; then
                        printf 'conversation=dedicated run=run-second\n' >&2
                        printf 'project_session=second run=run-work-two source_run=run-second\n' >&2
                        printf 'project_session_end=completed run=run-work-two source_run=run-second\n' >&2
                        printf 'Second answer'
                        exit 0
                    fi
                    printf 'conversation=dedicated run=run-chat\n' >&2
                    if [ "$6" = 'Refuse launch' ]; then
                        printf 'Answer'
                        printf 'callosum: workspace is busy\n' >&2
                        exit 1
                    fi
                    if [ "$6" = 'Hold work' ]; then
                        finish() {
                            printf '%s' "$1" > work-outcome
                            printf 'project_session_end=%s run=run-work source_run=run-chat\n' "$1" >&2
                            printf 'Saved before exit'
                        }
                        trap 'finish cancelled; exit 130' INT
                        printf 'start\n' >> work-starts
                        printf 'project_session=assigned run=run-work source_run=run-chat\n' >&2
                        # Other runs cannot settle this work; stdout arrives only on return.
                        printf 'project_session_end=failed run=unrelated source_run=run-chat\n' >&2
                        printf 'project_session_end=failed run=run-work source_run=unrelated\n' >&2
                        for ((i=0;i<250;i++)); do
                            [ -f release-work ] && break
                            /bin/sleep .02
                        done
                        [ -f release-work ] || exit 9
                        outcome=$(/bin/cat release-work)
                        finish "$outcome"
                        [ "$outcome" = completed ] || exit 1
                    else
                        printf 'Answer'
                        if [ "$6" = 'Start a session' ]; then
                            printf 'project_session=assigned run=run-work source_run=run-chat\n' >&2
                        fi
                    fi
                    ;;
                'project assign')
                    printf 'conversation=assigned run=run-work\n' >&2
                    if [ "$6" = 'Hold assignment' ]; then
                        for ((i=0;i<250;i++)); do
                            [ -f release-work ] && break
                            /bin/sleep .02
                        done
                        [ -f release-work ] || exit 9
                    fi
                    printf 'Work output'
                    ;;
                'project takeover') printf '%s\n' '{"version":1}' ;;
                'read readiness')
                    printf '%s\n' '{"version":1,"configured":false,"missing":["SOMA_UPSTREAM"],"model":"fixture-model","upstream":""}'
                    ;;
                'read threads')
                    printf '%s\n' '{"version":1,"threads":[{"id":"assigned","workspace":"\#(f.checkout.path)","title":"Release notes","state":"completed","updated":"2026-07-12T10:00:00Z"},{"id":"dedicated","workspace":"\#(f.checkout.path)","title":"Agent chat","state":"completed","updated":"2026-07-12T10:00:00Z"},{"id":"other","workspace":"/different-checkout","title":"Outside work","state":"completed","updated":"2026-07-12T10:00:00Z"}]}'
                    ;;
                'read conversation')
                    if [ "$3" = dedicated ] && [ -f work-starts ]; then
                        printf '%s' '{"version":1,"id":"dedicated","turns":[{"run_id":"run-chat","prompt":"Hold work","steering":[],"outcome":"completed","answer":"Saved before exit"'
                        if [ -f work-outcome ]; then
                            printf ',"project_session":{"conversation_id":"assigned","run_id":"run-work","outcome":"%s"}' "$(/bin/cat work-outcome)"
                        fi
                        if [ -f work-outcome ] && [ "$(/bin/cat work-outcome)" = completed ]; then
                            printf '%s' '},{"run_id":"report","project_session_reply":true,"prompt":"","steering":[],"outcome":"completed","answer":"Committed abc123."'
                        fi
                        printf '}]}\n'
                    elif [ "$3" = assigned ] && [ -f work-starts ]; then
                        outcome=unfinished
                        answer=""
                        if [ -f work-outcome ]; then outcome=completed; answer="Finished review"; fi
                        printf '%s\n' '{"version":1,"id":"assigned","turns":[{"run_id":"run-work","prompt":"Review","steering":[],"outcome":"'"$outcome"'","answer":"'"$answer"'"}]}'
                    elif [ "$3" = dedicated ]; then
                        printf '%s\n' '{"version":1,"id":"dedicated","turns":[{"run_id":"run-chat","prompt":"Ask Ada","steering":[],"outcome":"completed","answer":"Answer"}]}'
                    else
                        printf '%s\n' '{"version":1,"id":"assigned","turns":[]}'
                    fi
                    ;;
                *) exit 2 ;;
                esac
                """#)
            defaults = UserDefaults(suiteName: "agent-chats-\(UUID())")!
            environment = ["PATH": "", "CALLOSUM_BIN": bin.path]
            model = AppModel(defaults: defaults, environment: environment)
        }
    }
}
