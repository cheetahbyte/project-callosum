import AppKit
@testable import CallosumDesktopUI
import SwiftUI
import Testing

@MainActor @Observable private final class PanelState { var open = false }

/// A message field that is focused while its panel scales open, as in the menu bar.
private struct ScalingPanel: View {
    let state: PanelState
    @State var draft: String
    @FocusState private var focused: Bool

    var body: some View {
        MessageField(placeholder: "Message Ada", draft: $draft, focused: $focused, skills: nil) {}
            .modifier(RealignsTextAtFullSize())
            .padding(12)
            .frame(width: 340)
            .scaleEffect(state.open ? 1 : 0.12, anchor: .top)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .onChange(of: state.open, initial: true) { focused = state.open }
    }
}

private final class KeyPanel: NSPanel {
    override var canBecomeKey: Bool { true }
    override func constrainFrameRect(_ frameRect: NSRect, to screen: NSScreen?) -> NSRect { frameRect }
}

// Serialized because only one window at a time can hold focus.
@MainActor @Test(.serialized, arguments: ["", "One line", "Two\nlines"])
func textStaysInPlaceWhenItsPanelScalesOpen(draft: String) async throws {
    _ = NSApplication.shared
    let state = PanelState()
    let view = NSHostingView(rootView: ScalingPanel(state: state, draft: draft))
    view.sizingOptions = []
    view.safeAreaRegions = []
    // Off screen, and without activating the test process.
    let window = KeyPanel(contentRect: NSRect(x: -5000, y: -5000, width: 340, height: 120),
                          styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
    window.isReleasedWhenClosed = false
    window.contentView = view
    window.orderFrontRegardless()
    window.makeKey()
    defer { window.orderOut(nil) }

    // Reopening places the text differently from the first time.
    for _ in 1...3 {
        try await Task.sleep(for: .milliseconds(400))
        withAnimation(.smooth(duration: 0.3)) { state.open = true }
        try await Task.sleep(for: .milliseconds(900))
        let editor = try #require(window.firstResponder as? NSTextView, "the field has focus")
        let field = try #require(editor.delegate as? NSTextField)
        let offset = editor.convert(editor.bounds, to: view).minY - field.convert(field.bounds, to: view).minY
        // AppKit can still round by a point or so; without realignment it is up to 4.
        #expect(abs(offset) <= 1.5, "the text is \(offset) points off")
        withAnimation(.easeOut(duration: 0.22)) { state.open = false }
    }
}
