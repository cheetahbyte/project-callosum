import AppKit
import SwiftUI

/// A toolbar menu built on click. SwiftUI's `Menu` realizes every item whenever
/// the toolbar updates, which is slow with many checkouts.
struct LazyMenuButton<Label: View>: View {
    let items: () -> [NSMenuItem]
    @ViewBuilder let label: () -> Label
    @State private var anchor = NSView()

    var body: some View {
        Button {
            let menu = NSMenu()
            menu.autoenablesItems = false
            menu.items = items()
            menu.popUp(positioning: nil, at: NSPoint(x: 0, y: anchor.isFlipped ? anchor.bounds.maxY + 6 : -6), in: anchor)
        } label: {
            label().background(MenuAnchor(view: anchor))
        }
    }
}

private struct MenuAnchor: NSViewRepresentable {
    let view: NSView
    func makeNSView(context: Context) -> NSView { view }
    func updateNSView(_ view: NSView, context: Context) {}
}

final class ActionMenuItem: NSMenuItem {
    private let handler: () -> Void

    init(_ title: String, image: String? = nil, selected: Bool = false, enabled: Bool = true, handler: @escaping () -> Void) {
        self.handler = handler
        super.init(title: title, action: #selector(runHandler), keyEquivalent: "")
        target = self
        isEnabled = enabled
        state = selected ? .on : .off
        if let image { self.image = NSImage(systemSymbolName: image, accessibilityDescription: nil) }
    }

    @available(*, unavailable)
    required init(coder: NSCoder) { fatalError("init(coder:) is unavailable") }

    @objc private func runHandler() { handler() }
}
