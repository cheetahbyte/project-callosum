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
        #expect(chat.startedSessionID == "assigned")
        #expect(chat.conversationID == "dedicated")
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
                    printf '%s\n' '{"version":1,"agents":[{"project_id":"one","project_name":"First","id":"ada","name":"Ada","workspace":"\#(f.checkout.path)"}]}'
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
                    printf 'conversation=dedicated run=run-chat\n' >&2
                    printf 'Answer'
                    if [ "$6" = 'Start a session' ]; then
                        printf 'project_session=assigned run=run-work source_run=run-chat\n' >&2
                    fi
                    ;;
                'project assign')
                    printf 'conversation=assigned run=run-work\n' >&2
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
                    if [ "$3" = dedicated ]; then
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
