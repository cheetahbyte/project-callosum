import CallosumKit
import Foundation
import Testing

@Suite struct AssistantProfileTests {
    @Test func readsUnversionedProfileByStableID() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", #"""
            printf '%s\n' '{"instructions":"line one\nline two","skills":["gone","review"],"available":["review","notes"],"revision":"r2"}'
            """#)
        let profile = try await Callosum(executable: tool, checkout: fixture.checkout).assistantProfile(id: "a7")
        #expect(try fixture.arguments(of: "callosum") == ["assistant", "profile", "a7"])
        #expect(try fixture.directory(of: "callosum") == fixture.checkout.path)
        #expect(profile.instructions == "line one\nline two")
        #expect(profile.skills == ["gone", "review"])
        #expect(profile.available == ["review", "notes"])
        #expect(profile.revision == "r2")
    }

    @Test func writesOnlyReplacementFieldsToStdinAndReturnsSavedProfile() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", #"""
            cat > '\#(fixture.root.path)/stdin.json'
            echo '{"instructions":"saved","skills":[],"available":["review"],"revision":"r2"}'
            """#)
        let instructions = "- Read \"this\"\nThen reply. 🪶"
        let profile = try await Callosum(executable: tool, checkout: fixture.checkout)
            .setAssistantProfile(id: "a7", instructions: instructions, skills: [], revision: "r1")
        let data = try Data(contentsOf: fixture.root.appendingPathComponent("stdin.json"))
        struct Replacement: Decodable { let instructions: String; let skills: [String] }
        let replacement = try JSONDecoder().decode(Replacement.self, from: data)
        let object = try #require(JSONSerialization.jsonObject(with: data) as? [String: Any])
        #expect(Set(object.keys) == ["instructions", "skills", "revision"])
        #expect(object["revision"] as? String == "r1")
        #expect(replacement.instructions == instructions)
        #expect(replacement.skills.isEmpty)
        #expect(try fixture.arguments(of: "callosum") == ["assistant", "profile", "a7", "--set"])
        #expect(profile.instructions == "saved")
        #expect(profile.available == ["review"])
    }

    @Test func refusalUsesStderrEvenWhenStdoutLooksValid() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", #"""
            echo '{"instructions":"","skills":[],"available":[],"revision":"r2"}'
            printf 'skill not available' >&2
            exit 2
            """#)
        let callosum = Callosum(executable: tool, checkout: fixture.checkout)
        await #expect(throws: CommandError.failed(status: 2, stderr: "skill not available")) {
            _ = try await callosum.setAssistantProfile(id: "a7", instructions: "", skills: ["gone"], revision: "r1")
        }
    }
}
