@testable import CallosumDesktopUI
import Foundation
import Testing

@MainActor @Suite struct AssistantProfileEditorTests {
    @Test func unavailableSkillCanBeRemovedAndReplacementsKeepSkillOrder() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", #"""
            case "$1|$2|$3|$4" in
              'assistant|profile|assistant-9|')
                printf '%s\n' '{"instructions":"old","skills":["gone","review"],"available":["notes","review"],"revision":"r1"}' ;;
              'assistant|profile|assistant-9|--set')
                cat > '\#(fixture.root.path)/replacement'
                printf '%s\n' '{"instructions":"new\nline","skills":["review","notes"],"available":["notes","review"],"revision":"r1"}' ;;
              *) exit 2 ;;
            esac
            """#)
        let editor = AssistantProfileEditor(target: .init(id: "assistant-9", executable: tool, checkout: fixture.checkout))
        await editor.load()
        #expect(editor.skillNames == ["gone", "notes", "review"])
        #expect(editor.skills == ["gone", "review"])
        #expect(!editor.isAvailable("gone"))
        #expect(!editor.canSave)
        #expect(try fixture.arguments(of: "callosum") == ["assistant", "profile", "assistant-9"])

        editor.setSkill("gone", selected: false)
        editor.setSkill("gone", selected: true)
        editor.setSkill("notes", selected: true)
        editor.instructions = "new\nline"
        #expect(editor.canSave)
        await editor.save()

        struct Replacement: Decodable { let instructions: String; let skills: [String] }
        let data = try Data(contentsOf: fixture.root.appendingPathComponent("replacement"))
        let replacement = try JSONDecoder().decode(Replacement.self, from: data)
        #expect(replacement.instructions == "new\nline")
        #expect(replacement.skills == ["review", "notes"])
        #expect(editor.skillNames == ["notes", "review"])
        #expect(!editor.canSave)
        #expect(editor.saveError == nil)
    }

    @Test func failedSavePreservesDraftAndRevertRestoresSavedValues() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", #"""
            case "$1|$2|$3|$4" in
              'assistant|profile|assistant-5|')
                printf '%s\n' '{"instructions":"before","skills":["notes"],"available":["notes"],"revision":"r1"}' ;;
              'assistant|profile|assistant-5|--set')
                cat >/dev/null
                echo 'callosum: profile could not be saved' >&2
                exit 1 ;;
              *) exit 2 ;;
            esac
            """#)
        let editor = AssistantProfileEditor(target: .init(id: "assistant-5", executable: tool, checkout: fixture.checkout))
        await editor.load()
        editor.instructions = ""
        editor.setSkill("notes", selected: false)
        await editor.save()
        #expect(editor.saveError?.contains("profile could not be saved") == true)
        #expect(editor.instructions.isEmpty)
        #expect(editor.skills.isEmpty)
        #expect(editor.canSave)

        editor.revert()
        #expect(editor.instructions == "before")
        #expect(editor.skills == ["notes"])
        #expect(editor.saveError == nil)
        #expect(!editor.canSave)
    }

    @Test func staleSaveKeepsTheDraftUntilReloadReadsTheOutsideEdit() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", #"""
            root='\#(fixture.root.path)'
            if [ "$4" = --set ]; then
              cat > "$root/sent"
              : > "$root/edited"
              echo 'callosum: the profile changed since it was loaded' >&2
              exit 1
            fi
            if [ -f "$root/edited" ]; then
              echo '{"instructions":"outside","skills":[],"available":[],"revision":"r2"}'
            else
              echo '{"instructions":"before","skills":[],"available":[],"revision":"r1"}'
            fi
            """#)
        let editor = AssistantProfileEditor(target: .init(id: "a", executable: tool, checkout: fixture.checkout))
        await editor.load()
        editor.instructions = "draft"
        await editor.save()
        let sent = try String(contentsOf: fixture.root.appendingPathComponent("sent"), encoding: .utf8)
        #expect(sent.contains(#""revision":"r1""#))
        #expect(editor.instructions == "draft")
        #expect(editor.saveError?.contains("changed since") == true)

        await editor.reload()
        #expect(editor.instructions == "outside")
        #expect(editor.saveError == nil)
    }
}
