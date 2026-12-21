import BeautifulMermaid
import SwiftUI

struct TranscriptCodeBlock: View {
    let language: String?
    let contents: String
    let diagram: Bool
    @State private var showCode = false
    @Environment(\.colorSchemeContrast) private var contrast

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 12) {
                Text(verbatim: language ?? "Code")
                    .font(.system(size: 11, weight: .medium, design: .monospaced))
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                Spacer(minLength: 0)
                if diagram {
                    Picker("Mermaid view", selection: $showCode) {
                        Text("Diagram").tag(false)
                        Text("Code").tag(true)
                    }
                    .pickerStyle(.segmented)
                    .labelsHidden()
                    .fixedSize()
                    .controlSize(.small)
                }
                TranscriptCopyButton(title: "Copy code", text: contents)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            .padding(.leading, 12)
            .padding(.trailing, 4)
            Divider()
            if diagram && !showCode {
                MermaidPreview(source: contents, fallback: source)
                    .id(contents)
            } else {
                source
            }
        }
        .background(.quaternary.opacity(0.5), in: .rect(cornerRadius: 8))
        .overlay {
            if contrast == .increased {
                RoundedRectangle(cornerRadius: 8).strokeBorder(.secondary)
                    .allowsHitTesting(false)
            }
        }
    }

    private var source: some View {
        ScrollView(.horizontal) {
            Text(verbatim: contents)
                .font(.system(size: 13, design: .monospaced))
                .lineSpacing(3)
                .fixedSize()
                .padding(12)
        }
    }
}

private struct MermaidPreview<Fallback: View>: View {
    let source: String
    let fallback: Fallback
    @Environment(\.colorScheme) private var scheme
    @State private var image: CGImage?
    @State private var failed = false

    var body: some View {
        Group {
            if let image {
                Image(image, scale: 2, label: Text("Mermaid diagram. Select Code to read the source."))
                    .resizable().scaledToFit()
                    .frame(maxWidth: CGFloat(image.width) / 2)
                    .frame(maxWidth: .infinity)
                    .padding(8)
            } else if failed {
                Label("Diagram unavailable. Showing code instead.", systemImage: "info.circle")
                    .font(.callout).foregroundStyle(.secondary).padding([.top, .horizontal], 12)
                fallback
            } else {
                ProgressView("Rendering diagram…").controlSize(.small).padding()
            }
        }
        .task(id: scheme) {
            let rendered = await DiagramRenderer.shared.render(source, dark: scheme == .dark)
            guard !Task.isCancelled else { return }
            image = rendered
            failed = rendered == nil
        }
    }
}

/// Serialize layout off the main actor and bound the bitmap before allocating it.
actor DiagramRenderer {
    static let shared = DiagramRenderer()

    func render(_ source: String, dark: Bool) -> CGImage? {
        guard !Task.isCancelled, source.utf8.count <= 16_384 else { return nil }
        let renderer = MermaidImageRenderer(theme: (dark ? DiagramTheme.zincDark : .zincLight).withTransparent())
        guard let diagram = try? renderer.prepare(from: source), !Task.isCancelled else { return nil }
        let size = diagram.bounds.size
        guard size.width > 1, size.height > 1, size.width * size.height <= 3_000_000,
              let context = CGContext(data: nil, width: Int(ceil(size.width * 2)), height: Int(ceil(size.height * 2)),
                                      bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpaceCreateDeviceRGB(),
                                      bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { return nil }
        // PreparedDiagram draws from the top left; a bitmap context starts at the bottom left.
        context.translateBy(x: 0, y: CGFloat(context.height))
        context.scaleBy(x: 2, y: -2)
        diagram.render(context, diagram.bounds)
        return context.makeImage()
    }
}
