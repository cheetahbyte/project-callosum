import SwiftUI

struct TranscriptScrollView<Content: View>: View {
    @ViewBuilder let content: () -> Content
    @State private var position = ScrollPosition(edge: .bottom)
    @State private var awayFromLatest = false

    var body: some View {
        ScrollView { content() }
            .defaultScrollAnchor(.bottom)
            .scrollPosition($position)
            .onScrollGeometryChange(for: Bool.self) { geometry in
                geometry.contentSize.height - geometry.visibleRect.maxY > 80
            } action: { _, away in
                awayFromLatest = away
            }
            .overlay(alignment: .bottomTrailing) {
                if awayFromLatest {
                    Button("Jump to latest", systemImage: "arrow.down") {
                        position.scrollTo(edge: .bottom)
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
