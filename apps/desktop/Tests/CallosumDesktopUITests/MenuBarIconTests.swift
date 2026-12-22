@testable import CallosumDesktopUI
import CallosumKit
import CoreGraphics
import Testing

@Test func menuBarSilhouetteFollowsACustomAvatar() throws {
    let avatar = try #require(AssistantAvatar.proposal(#"""
    {"body":{"path":"M20 30 L80 30 80 70 Q50 90 20 70 Z"},"eyes":{"x":50,"y":50,"spacing":30,"scale":1},"material":"soft","color":"#ff0000"}
    """#))
    let silhouette = AvatarSilhouette(avatar)
    #expect(silhouette.outline.boundingBoxOfPath == CGRect(x: 20, y: 30, width: 60, height: 50))
    #expect(silhouette.eyes.map(\.midX) == [35, 65])
    #expect(silhouette.eyes.allSatisfy { silhouette.outline.contains(CGPoint(x: $0.midX, y: $0.midY)) })
}

@Test func menuBarSilhouetteHasADefault() {
    let silhouette = AvatarSilhouette(nil)
    #expect(silhouette.outline.boundingBoxOfPath.width == 80)
    #expect(silhouette.eyes.count == 2)
}

@Test(arguments: ["", "L10 10Z", "M10 10 A4 4 0 0 1 16 45Z", "M10 10 C20 20 30 30Z", "M10Z"])
func menuBarSilhouetteRejectsPathsItCannotDraw(source: String) {
    #expect(AvatarSilhouette.path(source) == nil)
}

@Test func menuBarSilhouetteReadsExponents() throws {
    let path = try #require(AvatarSilhouette.path("M1e1 10L2.5e+1,10L25 -.5Z"))
    #expect(path.boundingBoxOfPath == CGRect(x: 10, y: -0.5, width: 15, height: 10.5))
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
