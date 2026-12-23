@testable import CallosumDesktopUI
import AppKit
import BotMascot
import CallosumKit
import SwiftUI
import Testing

func bearDefinition() throws -> String {
    let file = URL(filePath: #filePath).deletingLastPathComponent().appending(path: "../../../../testdata/avatar/bear.json")
    return try String(contentsOf: file, encoding: .utf8)
}

@MainActor @Suite struct AvatarV2Tests {
    @Test func aPastedDefinitionGetsAPreviewAndKeepsItsCode() throws {
        let source = try bearDefinition()
        let blocks = AssistantMarkdownDocument("Here it is:\n```avatar\n" + source + "```").blocks
        guard case let .avatar(look, code) = blocks.last else {
            Issue.record("Expected an avatar preview, got \(blocks)")
            return
        }
        #expect(look.name == "Bear")
        #expect(code == source)
    }

    @Test func theRendererDrawsPaletteAndFeatures() async throws {
        let look = try #require(AssistantAvatar.proposal(bearDefinition()))
        let frame = try await draw(look)
        let muzzle = try frame.color(38, 74), fur = try frame.color(22, 62), corner = try frame.color(3, 97)
        #expect(muzzle.greenComponent > fur.greenComponent + 0.2, "a cream muzzle on brown fur: \(muzzle), \(fur)")
        #expect(fur.redComponent > fur.blueComponent + 0.2, "the palette's own brown: \(fur)")
        #expect(corner.alphaComponent == 0)
    }

    @Test func aColorOverrideRecolorsOnlyTheBody() async throws {
        let source = try bearDefinition().replacing(#""version": 2,"#, with: ##""version": 2, "color": "#2040ff","##)
        let frame = try await draw(#require(AssistantAvatar.proposal(source)))
        let muzzle = try frame.color(38, 74), fur = try frame.color(22, 62)
        #expect(fur.blueComponent > fur.redComponent + 0.3, "\(fur)")
        #expect(muzzle.redComponent > muzzle.blueComponent, "\(muzzle)")
    }

    @Test func artTheRendererRefusesIsReported() async throws {
        let source = try bearDefinition().replacing(#""fill": "dark""#, with: #""fill": "missing""#)
        let look = try #require(AssistantAvatar.proposal(source))
        await #expect(throws: (any Error).self) { _ = try await draw(look) }
    }

    @Test func theMenuBarShowsTheMergedBody() throws {
        let icon = AvatarSilhouette(try AssistantAvatar.proposal(bearDefinition()))
        let box = icon.outline.boundingBoxOfPath
        #expect(abs(box.minX - 11) < 0.1 && abs(box.minY - 11) < 0.1 && abs(box.maxX - 89) < 0.1 && abs(box.maxY - 88) < 0.1)
        #expect(icon.outline.subpaths == 1, "no lines where the ears overlap the head")
        #expect(icon.outline.contains(CGPoint(x: 20, y: 20)) && icon.outline.contains(CGPoint(x: 50, y: 80)))
        #expect(!icon.outline.contains(CGPoint(x: 50, y: 15)), "a gap between the ears")
        #expect(icon.eyes == [CGRect(x: 35.5, y: 40.5, width: 4, height: 11), CGRect(x: 60.5, y: 40.5, width: 4, height: 11)])
    }

    @Test func theMenuBarKeepsAHole() throws {
        let icon = AvatarSilhouette(try box("M20 20H80V80H20ZM45 60V70H55V60Z"))
        #expect(!icon.outline.contains(CGPoint(x: 50, y: 65)))
        #expect(icon.outline.contains(CGPoint(x: 50, y: 50)))
    }

    /// Different ways to write the same outline.
    @Test(arguments: [
        ("M20 20L80 20L80 80L20 80Z", "m20 20h60v60h-60z"),
        ("M20 20L80 20L80 80L20 80Z", "M20,20 80,20 80,80 20,80"),
        ("M20 20L80 20L80 80L20 80Z", "M2e1 20H80V80H20ZM30 30h.5.5v5z"),
        ("M20 50C20 10 80 10 80 50C80 90 20 90 20 50Z", "M20 50C20 10 80 10 80 50S20 90 20 50Z"),
        ("M20 50Q20 20 50 20Q80 20 80 50Q80 80 50 80Q20 80 20 50Z", "M20 50q0-30 30-30t30 30t-30 30t-30-30z"),
        ("M20 50C20 33.431 33.431 20 50 20C66.569 20 80 33.431 80 50C80 66.569 66.569 80 50 80C33.431 80 20 66.569 20 50Z",
         "M20 50A30 30 0 0 1 80 50A30 30 0 0 1 20 50Z"),
        ("M20 50C20 33.431 33.431 20 50 20C66.569 20 80 33.431 80 50C80 66.569 66.569 80 50 80C33.431 80 20 66.569 20 50Z",
         "M20 50a1 1 0 0 1 60 0 1 1 0 0 1-60 0z"),
    ])
    func theMenuBarReadsEveryPathCommand(native: String, path: String) throws {
        let custom = ##"{"body":{"path":"\##(native)"},"eyes":{"x":50,"y":50,"spacing":18,"scale":1},"material":"soft","color":"#ff0000"}"##
        let expected = try BotSilhouette(shape: #require(AssistantAvatar.proposal(custom)).mascotShape).outline
        let outline = AvatarSilhouette(try box(path)).outline
        for x in stride(from: 10.5, to: 91, by: 2) {
            for y in stride(from: 10.5, to: 91, by: 2) {
                let point = CGPoint(x: x, y: y)
                #expect(outline.contains(point) == expected.contains(point), "\(point)")
            }
        }
    }

    @Test func theMenuBarTellsLargeArcsFromSmallOnes() throws {
        // From the left to the bottom of a circle around 50,50, or a quarter circle around 30,70.
        let large = AvatarSilhouette(try box("M30 50A20 20 0 1 1 50 70Z")).outline
        let small = AvatarSilhouette(try box("M30 50A20 20 0 0 1 50 70Z")).outline
        #expect(large.contains(CGPoint(x: 62, y: 38)) && !small.contains(CGPoint(x: 62, y: 38)))
        #expect(small.contains(CGPoint(x: 42, y: 59)) && !small.contains(CGPoint(x: 46, y: 54)))
    }

    @Test(arguments: ["", "L20 20H80V80Z", "M20 20H80V80L20Z", "M20 20H80V80H20ZX", "M20 50A30 30 0 2 1 80 50Z"])
    func theMenuBarFallsBackForAnUnreadableBody(path: String) throws {
        #expect(AvatarSilhouette(try box(path)).outline == AvatarSilhouette(nil).outline)
    }

    private func box(_ path: String) throws -> AssistantAvatar {
        try #require(AssistantAvatar.proposal(
            #"{"version":2,"id":"box","name":"Box","body":{"path":"\#(path)"},"eyes":{"x":50,"y":40,"spacing":18,"scale":1}}"#))
    }

    /// Draws the app's avatar view with the native renderer and waits for its first frame.
    private func draw(_ look: AssistantAvatar) async throws -> NSBitmapImageRep {
        var failure: (any Error)?
        let view = NSHostingView(rootView: AssistantAvatarView(avatar: look, onError: { failure = $0 })
            .frame(width: 100, height: 100).environment(\.scenePhase, .active))
        view.frame = CGRect(x: 0, y: 0, width: 100, height: 100)
        let window = NSWindow(contentRect: view.frame, styleMask: .borderless, backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = view
        defer { window.close() }
        let deadline = ContinuousClock.now + .seconds(20)
        while ContinuousClock.now < deadline {
            view.layoutSubtreeIfNeeded()
            if let failure { throw failure }
            let frame = try #require(view.bitmapImageRepForCachingDisplay(in: view.bounds))
            view.cacheDisplay(in: view.bounds, to: frame)
            if try frame.color(50, 25).alphaComponent > 0.9 { return frame }
            try await Task.sleep(for: .milliseconds(30))
        }
        throw CancellationError()
    }
}

private extension NSBitmapImageRep {
    /// The color at a point of the mascot's 100 × 100 space.
    func color(_ x: Int, _ y: Int) throws -> NSColor {
        try #require(colorAt(x: x * pixelsWide / 100, y: y * pixelsHigh / 100)?.usingColorSpace(.sRGB))
    }
}

private extension CGPath {
    var subpaths: Int {
        var count = 0
        applyWithBlock { if $0.pointee.type == .moveToPoint { count += 1 } }
        return count
    }
}
