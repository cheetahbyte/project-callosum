import AppKit
import SwiftUI

/// The reading surface uses desktop blur; Liquid Glass belongs to the controls.
struct WindowSurface: View {
    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency
    @Environment(\.colorSchemeContrast) private var contrast

    var body: some View {
        Group {
            if reduceTransparency || contrast == .increased {
                Color(nsColor: .windowBackgroundColor)
            } else {
                BehindWindowMaterial()
                    .overlay {
                        if scheme == .dark {
                            LinearGradient(colors: [.indigo.opacity(0.13), .clear, .orange.opacity(0.09)],
                                           startPoint: .topTrailing, endPoint: .bottomLeading)
                        }
                    }
            }
        }
        .accessibilityHidden(true)
        .allowsHitTesting(false)
    }
}

private struct BehindWindowMaterial: NSViewRepresentable {
    func makeNSView(context: Context) -> NSVisualEffectView {
        let view = NSVisualEffectView()
        view.material = .sidebar
        view.blendingMode = .behindWindow
        view.state = .active
        return view
    }

    func updateNSView(_ view: NSVisualEffectView, context: Context) {}
}
