import AppKit
import Observation
import SwiftUI

/// Hosts content in its own view graph. Otherwise SwiftUI rebuilds the window's
/// toolbar on every content change. Titles and toolbars inside do not reach the window.
struct IsolatedView<Content: View>: NSViewRepresentable {
    let content: Content

    func makeNSView(context: Context) -> NSHostingView<Content> {
        let view = NSHostingView(rootView: content)
        view.sizingOptions = []
        return view
    }

    // The content observes the model itself. Only the inset crosses the boundary.
    func updateNSView(_ view: NSHostingView<Content>, context: Context) {
        let inset = context.environment.isolatedTopInset
        if view.additionalSafeAreaInsets.top != inset { view.additionalSafeAreaInsets.top = inset }
    }
}

extension EnvironmentValues {
    /// Extra top safe area for isolated content, which SwiftUI's own insets do not reach.
    @Entry var isolatedTopInset: CGFloat = 0
}

/// Applies a changed value one frame late, so slow window chrome never delays
/// the content the user clicked.
struct Settled<Value: Equatable & Sendable, Content: View>: View {
    let value: @MainActor @Sendable () -> Value
    let content: (Value) -> Content
    @State private var shown: Value

    init(value: @escaping @MainActor @Sendable () -> Value, @ViewBuilder content: @escaping (Value) -> Content) {
        self.value = value
        self.content = content
        _shown = State(initialValue: value())
    }

    var body: some View {
        // Observed outside body: reading the model here would update the window at once.
        content(shown).task { await settle(value, into: $shown) }
    }
}

/// Copies an observed value into `shown` one frame after each change, until cancelled.
@MainActor func settle<Value: Equatable & Sendable>(
    _ value: @escaping @MainActor @Sendable () -> Value, into shown: Binding<Value>
) async {
    for await _ in Observations(value) {
        await nextFrame()
        let latest = value()
        if shown.wrappedValue != latest { shown.wrappedValue = latest }
    }
}

/// Resumes after the current update has been committed to the screen.
@MainActor func nextFrame() async {
    await withCheckedContinuation { continuation in
        CFRunLoopPerformBlock(CFRunLoopGetMain(), CFRunLoopMode.commonModes.rawValue) {
            CATransaction.flush()
            DispatchQueue.main.async { continuation.resume() }
        }
        CFRunLoopWakeUp(CFRunLoopGetMain())
    }
}
