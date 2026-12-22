@testable import CallosumDesktopUI
import BotMascot
import CallosumKit
import CoreGraphics
import Testing

@Test(arguments: AssistantAvatar.shapes)
func menuBarSilhouetteUsesTheSelectedPreset(shape: String) throws {
    let avatar = AssistantAvatar(shape: shape, material: "soft", color: "#ff0000")
    let icon = AvatarSilhouette(avatar)
    let expected = try BotSilhouette(shape: shape)
    #expect(icon.outline == expected.outline)
    #expect(icon.eyes == expected.eyes)
}

@Test func menuBarSilhouetteFollowsACustomAvatar() throws {
    let avatar = try #require(AssistantAvatar.proposal(#"""
    {"body":{"path":"M20 30 L80 30 80 70 Q50 90 20 70 Z"},"eyes":{"x":50,"y":50,"spacing":30,"scale":1},"material":"soft","color":"#ff0000"}
    """#))
    let silhouette = AvatarSilhouette(avatar)
    #expect(silhouette.outline.boundingBoxOfPath == CGRect(x: 20, y: 30, width: 60, height: 50))
    #expect(silhouette.eyes.map(\.midX) == [35, 65])
    #expect(silhouette.eyes.allSatisfy { silhouette.outline.contains(CGPoint(x: $0.midX, y: $0.midY)) })
}

@Test func menuBarSilhouetteFallsBackToChatForMissingOrInvalidAvatars() throws {
    let expected = try BotSilhouette(shape: "chat")
    let unknown = AssistantAvatar(shape: "unknown", material: "soft", color: "#ff0000")
    for icon in [AvatarSilhouette(nil), AvatarSilhouette(unknown)] {
        #expect(icon.outline == expected.outline)
        #expect(icon.eyes == expected.eyes)
    }
}

@Test(arguments: ["#f472b6", "#ffffff", "#ffe600"])
func menuBarBubblesDarkenLightAvatarColorsForWhiteText(hex: String) throws {
    let contrast = BubbleTint.whiteContrast(try #require(BubbleTint.fill(hex: hex)))
    #expect(contrast >= BubbleTint.minimumContrast)
    #expect(contrast < BubbleTint.minimumContrast + 0.3, "no darker than needed")
}

@Test func menuBarBubblesKeepAvatarColorsThatAlreadyWork() {
    #expect(BubbleTint.fill(hex: "#1a3399") == [26.0 / 255, 51.0 / 255, 153.0 / 255])
    #expect(BubbleTint.fill(hex: "pink") == nil)
}
