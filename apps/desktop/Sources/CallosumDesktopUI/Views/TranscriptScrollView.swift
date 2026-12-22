import SwiftUI

struct TranscriptScrollView<Content: View>: View {
    @ViewBuilder let content: () -> Content
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var position = ScrollPosition(edge: .bottom)
    @State private var awayFromLatest = false

    var body: some View {
        ScrollView { content() }
            .defaultScrollAnchor(.bottom, for: .initialOffset)
            .defaultScrollAnchor(.bottom, for: .alignment)
            // Growing replies should follow the bottom only while the reader is there.
            .defaultScrollAnchor(awayFromLatest ? .top : .bottom, for: .sizeChanges)
            .scrollPosition($position)
            .onScrollGeometryChange(for: Bool.self) { geometry in
                geometry.contentSize.height - geometry.visibleRect.maxY > 80
            } action: { _, away in
                awayFromLatest = away
            }
            .overlay(alignment: .bottomTrailing) {
                if awayFromLatest {
                    Button("Jump to latest", systemImage: "arrow.down") {
                        withAnimation(reduceMotion ? nil : .easeOut(duration: 0.2)) {
                            position.scrollTo(edge: .bottom)
                        }
                    }
                    .labelStyle(.iconOnly)
                    .buttonStyle(.glass)
                    .buttonBorderShape(.circle)
                    .controlSize(.large)
                    .help("Jump to latest message")
                    .padding(16)
                }
            }
    }
}

extension View {
    /// Places a composer below a transcript, which fades out just above it.
    /// `safeAreaBar` would do this, but draws a hard line once the composer grows
    /// tall, as with attachments, whatever the scroll edge style. A backdrop would
    /// not match the window, which the desktop picture tints.
    func composerInset(@ViewBuilder _ composer: () -> some View) -> some View {
        mask {
            VStack(spacing: 0) {
                Color.black
                LinearGradient(colors: [.black, .clear], startPoint: .top, endPoint: .bottom).frame(height: 10)
            }
            // Down to the composer, but still under the toolbar.
            .ignoresSafeArea(.container, edges: [.top, .horizontal])
        }
        .safeAreaInset(edge: .bottom, spacing: 0, content: composer)
    }
}
