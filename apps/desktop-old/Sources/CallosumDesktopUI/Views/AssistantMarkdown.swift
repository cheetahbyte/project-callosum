import CallosumKit
import AppKit
import SwiftUI

/// Selectable, local-only rendering of an assistant's answer, including partial answers.
struct AssistantMarkdown: View {
    @Environment(\.avatarChat) private var avatarChat
    private let source: String
    let regions: [Region]

    init(_ source: String) {
        self.source = source
        regions = Self.cachedRegions(source)
    }

    private final class CachedRegions {
        let regions: [Region]
        init(_ regions: [Region]) { self.regions = regions }
    }

    // SwiftUI recreates this view far more often than its answer changes.
    @MainActor private static let cache: NSCache<NSString, CachedRegions> = {
        let cache = NSCache<NSString, CachedRegions>()
        cache.countLimit = 200
        return cache
    }()

    @MainActor private static func cachedRegions(_ source: String) -> [Region] {
        if let hit = cache.object(forKey: source as NSString) { return hit.regions }
        let regions = selectionRegions(AssistantMarkdownDocument(source))
        cache.setObject(CachedRegions(regions), forKey: source as NSString)
        return regions
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(regions.indices, id: \.self) { index in
                block(regions[index])
            }
        }
        .font(.system(size: 13))
        .lineSpacing(3)
        .frame(maxWidth: .infinity, alignment: .leading)
        .textSelection(.enabled)
        .environment(\.openURL, OpenURLAction { url in
            AssistantMarkdownDocument.allowsLink(url) ? .systemAction : .discarded
        })
        .contextMenu {
            Button("Copy Original Answer") { copy(source) }
        }
    }

    enum Region {
        case text(AttributedString)
        case code(String?, String, diagram: Bool)
        case avatar(AssistantAvatar, String)
        case table([AssistantMarkdownDocument.ColumnAlignment], [AttributedString], [[AttributedString]])
    }

    // Only independently scrolling surfaces need their own selection boundary.
    private static func selectionRegions(_ document: AssistantMarkdownDocument) -> [Region] {
        var regions: [Region] = []
        var text = AttributedString()
        var gap = 0
        func flush() {
            if !text.characters.isEmpty { regions.append(.text(tightenBlankLines(text))) }
            text = AttributedString()
            gap = 0
        }
        func append(_ part: AttributedString) {
            if !text.characters.isEmpty {
                text.append(AttributedString(String(repeating: "\n", count: gap + 1)))
            }
            gap = 0
            text.append(part)
        }
        for block in document.blocks {
            switch block {
            case let .literal(source): append(AttributedString(source))
            case let .prose(value): append(value)
            case let .gap(lines): gap = lines
            case let .heading(level, value):
                var heading = value
                heading.font = Font.system(size: level == 1 ? 20 : level == 2 ? 17 : 14, weight: .semibold)
                heading.accessibilityHeadingLevel = .init(rawValue: level) ?? .unspecified
                append(heading)
            case let .listItem(indent, marker, value):
                var prefix = AttributedString(String(repeating: " ", count: min(indent, 16)) + marker + " ")
                prefix.foregroundColor = Color.secondary
                append(prefix + value)
            case let .code(language, contents):
                flush()
                regions.append(.code(language, contents, diagram: false))
            case let .avatar(look, contents):
                flush()
                regions.append(.avatar(look, contents))
            case let .mermaid(contents):
                flush()
                regions.append(.code("mermaid", contents, diagram: true))
            case let .table(columns, header, rows):
                flush()
                regions.append(.table(columns, header, rows))
            }
        }
        flush()
        return regions
    }

    /// Shrinks empty lines so paragraphs sit closer than a full blank line, without
    /// splitting the text selection or changing the copied characters.
    private static func tightenBlankLines(_ text: AttributedString) -> AttributedString {
        var result = text
        var afterNewline = false
        for index in text.characters.indices {
            let isNewline = text.characters[index].isNewline
            if isNewline, afterNewline {
                result[index..<text.characters.index(after: index)].font = Font.system(size: 6)
            }
            afterNewline = isNewline
        }
        return result
    }

    @ViewBuilder private func block(_ region: Region) -> some View {
        switch region {
        case let .text(text):
            richText(text)
        case let .avatar(look, contents):
            TranscriptCodeBlock(language: "avatar", contents: contents, diagram: false,
                                proposal: avatarChat.map { AvatarProposal(look: look, target: $0) })
                .id(contents)
                .padding(.vertical, 8)
        case let .code(language, contents, diagram):
            TranscriptCodeBlock(language: language, contents: contents, diagram: diagram)
                .id(diagram ? contents : nil)
                .padding(.vertical, 8)
        case let .table(columns, header, rows):
            table(columns: columns, header: header, rows: rows)
                .padding(.vertical, 5)
        }
    }

    private func richText(_ value: AttributedString) -> Text {
        var styled = value
        for run in value.runs where run.inlinePresentationIntent?.contains(.code) == true {
            styled[run.range].font = .system(size: 12, weight: .medium, design: .monospaced)
            styled[run.range].backgroundColor = Color.primary.opacity(0.09)
        }
        return Text(styled)
    }

    private func table(
        columns: [AssistantMarkdownDocument.ColumnAlignment], header: [AttributedString], rows: [[AttributedString]]
    ) -> some View {
        ScrollView(.horizontal) {
            Grid(alignment: .leading, horizontalSpacing: 0, verticalSpacing: 0) {
                tableRow(header, columns: columns, header: true)
                Divider().gridCellUnsizedAxes(.horizontal)
                ForEach(rows.indices, id: \.self) { index in
                    if index > 0 { Divider().gridCellUnsizedAxes(.horizontal) }
                    tableRow(rows[index], columns: columns, header: false)
                }
            }
        }
    }

    private func tableRow(
        _ cells: [AttributedString], columns: [AssistantMarkdownDocument.ColumnAlignment], header: Bool
    ) -> some View {
        GridRow(alignment: .top) {
            ForEach(cells.indices, id: \.self) { index in
                let (alignment, textAlignment): (Alignment, TextAlignment) = switch columns[index] {
                case .leading: (.leading, .leading)
                case .center: (.center, .center)
                case .trailing: (.trailing, .trailing)
                }
                let cell = WidthCap(maxWidth: 280) {
                    richText(cells[index])
                        .font(.system(size: 13, weight: header ? .semibold : .regular))
                        .multilineTextAlignment(textAlignment)
                        .lineSpacing(3)
                        .fixedSize(horizontal: false, vertical: true)
                        .padding(.horizontal, 12)
                        .padding(.vertical, 8)
                }
                .frame(minWidth: 80, alignment: alignment)
                if header {
                    cell.gridColumnAlignment(alignment.horizontal)
                        .accessibilityAddTraits(.isHeader)
                } else {
                    cell
                }
            }
        }
    }

    private func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }
}

/// Caps the width before measuring height. In a horizontal scroll view, `frame(maxWidth:)` caps the
/// width but keeps the unwrapped one-line height, so wrapped cells overflow their row.
private struct WidthCap: Layout {
    let maxWidth: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = min(proposal.width ?? maxWidth, maxWidth)
        return subviews.first?.sizeThatFits(ProposedViewSize(width: width, height: nil)) ?? .zero
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews.first?.place(at: bounds.origin, proposal: ProposedViewSize(width: bounds.width, height: nil))
    }
}
