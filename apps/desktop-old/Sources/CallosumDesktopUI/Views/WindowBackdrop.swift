import AppKit
import SwiftUI

/// The desktop picture, heavily blurred, behind the whole window.
struct WindowBackdrop: View {
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        BehindWindowBlur()
            .overlay(Color(nsColor: .windowBackgroundColor).opacity(scheme == .dark ? 0.62 : 0.7))
            .ignoresSafeArea()
    }
}

private struct BehindWindowBlur: NSViewRepresentable {
    func makeNSView(context: Context) -> NSVisualEffectView {
        let view = NSVisualEffectView()
        view.material = .fullScreenUI
        view.blendingMode = .behindWindow
        view.state = .active
        return view
    }

    func updateNSView(_ view: NSVisualEffectView, context: Context) {}
}

/// Fades content out where it scrolls under the toolbar, so the backdrop stays unbroken.
struct FadesUnderToolbar: ViewModifier {
    func body(content: Content) -> some View {
        content.scrollEdgeEffectHidden(true, for: .top).mask {
            VStack(spacing: 0) {
                LinearGradient(stops: [
                    .init(color: .clear, location: 0.35),
                    .init(color: .black, location: 1),
                ], startPoint: .top, endPoint: .bottom)
                .frame(height: 64)
                Color.black
            }
            .ignoresSafeArea()
        }
    }
}
