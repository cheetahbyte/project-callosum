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
                'project chat')
                    [ "$3" = --id ] && [ -n "$4" ] && [ "$5" = Ada ] && [ $# -eq 6 ] || exit 8
                    if [ "$6" = busy ]; then echo 'callosum: workspace is busy' >&2; exit 1; fi
                    printf 'conversation=dedicated run=run-chat\n' >&2
                    printf 'Answer'
                    ;;
                'project assign')
                    printf 'conversation=assigned run=run-work\n' >&2
                    printf 'Work output'
                    ;;
                'project takeover') printf '%s\n' '{"version":1}' ;;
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
            model = AppModel(defaults: UserDefaults(suiteName: "agent-chats-\(UUID())")!,
                             environment: ["PATH": "", "CALLOSUM_BIN": bin.path])
        }
    }
}
