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
