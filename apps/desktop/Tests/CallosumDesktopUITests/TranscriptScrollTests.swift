import AppKit
@testable import CallosumDesktopUI
import SwiftUI
import Testing

@MainActor @Observable private final class StreamingReply {
    var lines = 20
    var frame: CGRect?
}

@MainActor @Test func transcriptFollowsGrowingReplyAtBottom() async throws {
    _ = NSApplication.shared
    let reply = StreamingReply()
    let view = NSHostingView(rootView: TranscriptScrollView {
        AssistantMarkdown(String(repeating: "A line of text\n\n", count: reply.lines))
            .onGeometryChange(for: CGRect.self) { $0.frame(in: .scrollView) } action: { frame in
                reply.frame = frame
            }
    })
    view.sizingOptions = []
    view.safeAreaRegions = []
    let panel = NSPanel(contentRect: NSRect(x: -5000, y: -5000, width: 340, height: 160),
                        styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
    panel.contentView = view
    panel.orderFrontRegardless()
    defer { panel.orderOut(nil) }
    var previousHeight: CGFloat = 160
    for lines in [20, 23, 40] {
        reply.lines = lines
        try await Task.sleep(for: .milliseconds(300))
        let frame = try #require(reply.frame)
        #expect(frame.height > previousHeight)
        previousHeight = frame.height
        #expect(abs(frame.maxY - 160) <= 1)
    }
}
