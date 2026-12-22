import CallosumKit
import Foundation
import Testing

@Suite struct AssistantAvatarV2Tests {
    @Test func aPastedBearIsAppliedUnchangedAndEqualsItsReload() async throws {
        let look = try #require(AssistantAvatar.proposal(bear()))
        #expect(look.name == "Bear" && look.material == "soft" && look.color == "#a8693f")

        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", "exit 0")
        try await Callosum(executable: tool, checkout: fixture.checkout).setAvatar(look, for: "ada-id")
        let args = try fixture.arguments(of: "callosum")
        #expect(Array(args.prefix(4)) == ["assistant", "avatar", "--", "ada-id"], "the art's ID is not the target")
        try #require(args.count == 5)
        #expect(try object(args[4]) == object(bear()))

        #expect(try saved(bear(), material: "soft", color: "#a8693f") == look)
    }

    @Test func renderOverridesSurviveApplyAndReload() async throws {
        let source = try edited(#""version": 2,"#, ##""version": 2, "material": "metal", "color": "#12ABEF","##)
        let look = try #require(AssistantAvatar.proposal(source))
        #expect(look.material == "metal" && look.color == "#12abef")
        #expect(look.palette?["body"] == "#a8693f")

        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", "exit 0")
        try await Callosum(executable: tool, checkout: fixture.checkout).setAvatar(look, for: "ada-id")
        #expect(try object(#require(fixture.arguments(of: "callosum").last)) == object(source.replacing("#12ABEF", with: "#12abef")))
        #expect(try saved(bear(), material: "metal", color: "#12abef") == look)
    }

    @Test(arguments: [
        (##""body": "#a8693f", "##, "", "#8e8e93"),
        ("#a8693f", "#A6f", "#aa66ff"),
        ("#a8693f", "#A8693F", "#a8693f"),
    ])
    func theDefaultColorIsThePaletteBody(old: String, new: String, color: String) throws {
        #expect(try AssistantAvatar.proposal(edited(old, new))?.color == color)
    }

    @Test func theOptionalFieldsMayBeAbsent() throws {
        let look = try #require(AssistantAvatar.proposal(
            #"{"version":2,"id":"box","name":"Box","body":{"path":"m20 20h60v60h-60z"},"eyes":{"x":50,"y":50,"spacing":18,"scale":1}}"#))
        #expect(look.palette == nil && look.features == nil && look.mouth == nil)
        #expect(look.material == "soft" && look.color == "#8e8e93")
    }

    @Test(arguments: [
        (#""version": 2"#, #""version": 1"#),
        (#""version": 2"#, #""version": 3"#),
        (#""version": 2,"#, ""),
        (#""version": 2,"#, #""version": 2, "script": "","#),
        (#""version": 2,"#, #""version": 2, "shape": "mug","#),
        (#""version": 2,"#, #""version": 2, "chosen": true,"#),
        (#""version": 2,"#, #""version": 2, "material": "paper","#),
        (#""version": 2,"#, #""version": 2, "material": null,"#),
        (#""version": 2,"#, #""version": 2, "color": "red","#),
        (#""id": "bear","#, ""),
        (#""name": "Bear","#, ""),
        (#""raise": 2"#, #""depth": 2"#),
        (#""raise": 2"#, #""raise": null"#),
        (#""raise": 2"#, #""raise": "2""#),
        (#""scale": 1"#, #""scale": 1, "blink": 1"#),
        (#""width": 12"#, #""width": 12, "teeth": 2"#),
        (#", "width": 12"#, ""),
        ("#a8693f", "brown"),
    ])
    func aMalformedDefinitionIsNoProposal(old: String, new: String) throws {
        #expect(try AssistantAvatar.proposal(edited(old, new)) == nil)
    }

    @Test func aProposalMayHave8192Bytes() throws {
        let source = try bear()
        let padding = String(repeating: " ", count: 8192 - source.utf8.count)
        #expect(AssistantAvatar.proposal(source + padding) != nil)
        #expect(AssistantAvatar.proposal(source + padding + " ") == nil)
    }

    private func bear() throws -> String {
        let file = URL(filePath: #filePath).deletingLastPathComponent().appending(path: "../../../../testdata/avatar/bear.json")
        return try String(contentsOf: file, encoding: .utf8)
    }

    /// Requires one occurrence, so a changed fixture can't turn a case into a no-op.
    private func edited(_ old: String, _ new: String) throws -> String {
        let source = try bear()
        try #require(source.ranges(of: old).count == 1)
        return source.replacing(old, with: new)
    }

    private func object(_ json: String) throws -> NSDictionary {
        try #require(JSONSerialization.jsonObject(with: Data(json.utf8)) as? NSDictionary)
    }

    /// The look as the runtime lists it: its own fields beside the original ones.
    private func saved(_ art: String, material: String, color: String) throws -> AssistantAvatar {
        let fields = NSMutableDictionary(dictionary: try object(art))
        fields.addEntries(from: ["shape": "custom", "chosen": true, "material": material, "color": color])
        return try JSONDecoder().decode(AssistantAvatar.self, from: JSONSerialization.data(withJSONObject: fields))
    }
}
