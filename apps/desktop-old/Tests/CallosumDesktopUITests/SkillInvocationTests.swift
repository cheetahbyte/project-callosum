import CallosumKit
@testable import CallosumDesktopUI
import Foundation
import Testing

@Suite @MainActor struct SkillInvocationTests {
    @Test(arguments: [true, false])
    func assistantCommandsAreNotSentAsTranscriptText(standalone: Bool) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", #"""
            if [ "$1 $2" = 'assistant chat-show' ]; then
              echo '{"version":1,"id":"main","turns":[]}'
              exit 0
            fi
            if [ "$1 $2" = 'read skills' ]; then
              echo '{"version":1,"skills":[{"name":"review","source":"user","description":"Review a change"},{"name":"test-plan","source":"user","description":"Plan focused tests"}]}'
              exit 0
            fi
            cp '\#(fixture.root.path)/callosum.log.argv' '\#(fixture.root.path)/turn.log.argv'
            echo 'callosum: skill review is unavailable; nothing was sent' >&2
            exit 1
            """#)
        let original = "/skill review   Check this"
        if standalone {
            let assistant = Assistant(id: "ada", name: "Ada", created: Date())
            let chat = StandaloneAssistantChat(assistant: assistant, owner: .local(Callosum(executable: tool, checkout: fixture.root)),
                                               activeAssistants: { [assistant] }, defaultModel: { .init(model: "chosen") })
            await chat.reload().value
            let skills = try await #require(chat.composerSkills).load()
            #expect(try fixture.arguments(of: "callosum") == ["read", "skills", "--user-only"])
            let fragment = SkillCommand(draft: "/skill rev")
            let match = try #require(fragment.matches(in: skills).first)
            #expect(fragment.matches(in: skills).map(\.name) == ["review"])
            #expect(match.source == .user)
            #expect(match.description == "Review a change")
            chat.draft = try #require(fragment.completing(with: match))
            #expect(chat.draft == "/skill review ")
            #expect(!chat.canSend)
            await chat.send().value
            #expect(chat.reply == nil)
            chat.draft = original
            await chat.send().value
            #expect(try fixture.arguments(of: "turn") == ["assistant", "chat", "--model", "chosen", "--skill", "review", "ada", "Check this"])
            #expect(chat.reply?.text == "Check this")
            #expect(chat.draft == original)
        } else {
            let entry = try JSONDecoder().decode(ProjectAgentChatEntry.self, from: Data(#"{"project_id":"p","project_name":"Project","id":"ada","name":"Ada","workspace":"\#(fixture.checkout.path)"}"#.utf8))
            let chat = ProjectAgentChatModel(entry: entry, executable: tool, defaultModel: { _ in .init(model: "chosen") })
            _ = try await chat.composerSkills.load()
            #expect(try fixture.arguments(of: "callosum") == ["read", "skills"])
            #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
            chat.draft = original
            await chat.send().value
            #expect(Array(try fixture.arguments(of: "turn").dropFirst(4)) == ["--model", "chosen", "--skill", "review", "Ada", "Check this"])
            #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
            #expect(chat.reply?.text == "Check this")
            #expect(chat.draft == original)
        }
    }

    @Test func ordinaryPromptsAndTheirWhitespaceAreNotRewritten() {
        for original in ["  look at this\n", "/skillful work", " /skill review this", "\n/skill review this"] {
            let draft = SkillCommand(draft: original)
            #expect(draft.query == nil)
            #expect(draft.message?.text == original)
            #expect(draft.message?.skill == nil)
            #expect(draft.steeringText == original)
        }
        #expect(SkillCommand(draft: "/skill review\n   ").message == nil)
        #expect(SkillCommand(draft: "/skill review Check this").query == nil)
    }

    @Test(arguments: [Detail.newConversation, .conversation("conv-a")])
    func ordinaryRefusalLeavesExactDraftAndSendsOnlyMessageAndSkill(destination: Detail) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        try fixture.write("", to: "host")
        try fixture.write("invalid_request", to: "start.mode")
        try fixture.bridge(refusal: "skill review is unavailable; nothing was sent")
        let tool = try fixture.script("callosum", #"""
            case "$1 $2" in
              'host bridge') exec '\#(fixture.root.path)/bridge' ;;
              'read conversations') echo '{"version":1,"conversations":[]}' ;;
              'read timeline') echo '{"version":1,"runs":[],"truncated":false}' ;;
              'read skills') echo '{"version":1,"skills":[{"name":"review","source":"project","description":"Review here"}]}' ;;
              'read conversation') echo '{"version":1,"id":"conv-a","turns":[]}' ;;
              *) exit 2 ;;
            esac
            """#)
        let defaults = UserDefaults(suiteName: "skills-\(UUID())")!
        let model = AppModel(defaults: defaults, environment: ["PATH": "", "CALLOSUM_BIN": tool.path])
        await model.selectCheckout(Checkout(path: fixture.checkout.path), detail: destination).value
        let catalog = try #require(model.composerSkills)
        #expect(try await catalog.load().map(\.source) == [.project])
        #expect(try fixture.arguments(of: "callosum") == ["read", "skills"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        model.composerModelChoice = .init(model: "chosen")
        model.draft = "/skill review   "
        #expect(!model.canRequestFollowUp)
        #expect(model.requestFollowUp() == nil)

        let original = "/skill review   Check this\nSecond line"
        model.draft = original
        await model.requestFollowUp()?.value
        let request = try #require(fixture.bridgeRequests().first { $0["op"] == AnyHashable("start") })
        #expect(request["model"] == AnyHashable("chosen") && request["skill"] == AnyHashable("review"))
        #expect(request["conversation_id"] == (destination == .newConversation ? nil : AnyHashable("conv-a")))
        #expect(request["prompt"] == AnyHashable("Check this\nSecond line"))
        #expect(model.composerHostedRun?.text == "Check this\nSecond line")
        #expect(model.draft == original)
    }
}
