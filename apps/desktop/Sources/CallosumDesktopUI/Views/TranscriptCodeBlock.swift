import BeautifulMermaid
import SwiftUI

struct TranscriptCodeBlock: View {
    let language: String?
    let contents: String
    let diagram: Bool
    var proposal: AvatarProposal? = nil
    @State private var showCode = false
    @State private var image: CGImage?
    @State private var failed = false
    @Environment(\.colorScheme) private var scheme
    @Environment(\.colorSchemeContrast) private var contrast

    var body: some View {
        let previewing = diagram && !showCode && !failed
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 8) {
                Text(verbatim: language ?? "code")
                    .font(.system(size: 11, weight: .semibold, design: .monospaced))
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                Spacer(minLength: 0)
                if diagram || proposal != nil {
                    HStack(spacing: 2) {
                        mode(diagram ? "Diagram" : "Preview", code: false)
                        mode("Code", code: true)
                    }
                    .accessibilityElement(children: .contain)
                    .accessibilityLabel(diagram ? "Mermaid view" : "Avatar view")
                }
                TranscriptCopyButton(title: previewing ? "Copy diagram" : "Copy code", text: contents,
                                     image: previewing ? image : nil)
                    .disabled(previewing && image == nil)
                    .font(.system(size: 11))
                    .foregroundStyle(.secondary)
            }
            .padding(.leading, 12)
            .padding(.trailing, 4)
            .frame(minHeight: 31)
            Divider()
            if let proposal, !showCode {
                proposal
            } else if diagram && !showCode {
                preview
            } else {
                source
            }
        }
        .background(Color.primary.opacity(0.03), in: shape)
        .overlay {
            shape.strokeBorder(contrast == .increased ? AnyShapeStyle(.secondary) : AnyShapeStyle(.separator.opacity(0.6)))
                .allowsHitTesting(false)
        }
    }

    private var shape: RoundedRectangle { RoundedRectangle(cornerRadius: 10) }

    private func mode(_ title: String, code: Bool) -> some View {
        let selected = showCode == code
        return Button { showCode = code } label: {
            Text(title)
                .font(.system(size: 11, weight: .medium))
                .foregroundStyle(selected ? .primary : .secondary)
                .padding(.horizontal, 8)
                .frame(height: 20)
                .background(.quaternary.opacity(selected ? 1 : 0), in: .rect(cornerRadius: 5))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private var source: some View {
        ScrollView(.horizontal) {
            HStack(alignment: .top, spacing: 10) {
                Text(verbatim: lineNumbers)
                    .foregroundStyle(.tertiary)
                    .multilineTextAlignment(.trailing)
                    .textSelection(.disabled)
                    .accessibilityHidden(true)
                Text(CodeHighlighter.highlight(displayed, language: language))
            }
            .font(.system(size: 12, design: .monospaced))
            .lineSpacing(4)
            .fixedSize()
            .padding(.horizontal, 12)
            .padding(.vertical, 11)
        }
    }

    private var lineNumbers: String {
        let count = displayed.split(omittingEmptySubsequences: false, whereSeparator: \.isNewline).count
        return (1...max(1, count)).map(String.init).joined(separator: "\n")
    }

    /// The line break before the closing fence would show as an empty last line.
    private var displayed: String {
        contents.last?.isNewline == true ? String(contents.dropLast()) : contents
    }

    private var preview: some View {
        Group {
            if let image {
                Image(image, scale: 2, label: Text("Mermaid diagram. Select Code to read the source."))
                    .resizable().scaledToFit()
                    .frame(maxWidth: CGFloat(image.width) / 2)
                    .frame(maxWidth: .infinity)
                    .padding(.horizontal, 16)
                    .padding(.top, 12)
                    .padding(.bottom, 20)
            } else if failed {
                Label("Diagram unavailable. Showing code instead.", systemImage: "info.circle")
                    .font(.callout).foregroundStyle(.secondary).padding([.top, .horizontal], 12)
                source
            } else {
                ProgressView("Rendering diagram…").controlSize(.small).padding()
            }
        }
        .task(id: scheme) {
            let rendered = await DiagramRenderer.shared.render(contents, dark: scheme == .dark)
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
        let renderer = MermaidImageRenderer(theme: (dark ? DiagramTheme.zincDark : .zincLight).withTransparent(),
                                            config: LayoutConfig(padding: 8))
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
        guard let drawn = Self.drawnBounds(context) else { return nil }
        return context.makeImage()?.cropping(to: drawn)
    }

    /// The library's margins are uneven, so the view supplies its own.
    private static func drawnBounds(_ context: CGContext) -> CGRect? {
        guard let data = context.data else { return nil }
        let pixels = data.assumingMemoryBound(to: UInt8.self)
        let (width, height, stride) = (context.width, context.height, context.bytesPerRow)
        func isDrawn(_ x: Int, _ y: Int) -> Bool { pixels[y * stride + x * 4 + 3] > 0 }
        func hasRow(_ y: Int) -> Bool { (0..<width).contains { isDrawn($0, y) } }
        guard let top = (0..<height).first(where: hasRow), let bottom = (0..<height).last(where: hasRow) else { return nil }
        func hasColumn(_ x: Int) -> Bool { (top...bottom).contains { isDrawn(x, $0) } }
        guard let left = (0..<width).first(where: hasColumn), let right = (0..<width).last(where: hasColumn) else { return nil }
        return CGRect(x: left, y: top, width: right - left + 1, height: bottom - top + 1)
    }
}
